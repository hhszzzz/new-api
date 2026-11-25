package modellab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	lmfpd "github.com/Ikaleio/lm-detector/sdk/go"
	"github.com/QuantumNous/new-api/common"
	"github.com/klauspost/compress/zstd"
)

const (
	lmfpBankDataSchema     = "lmfpd-data-v1"
	lmfpDetectorSchema     = "shared-detector-v2"
	maxBankBundleBytes     = 2 << 20
	maxBankChunkBytes      = 8 << 20
	maxBankCompressedBytes = 32 << 20
	maxBankDetectorBytes   = 64 << 20
	maxBankParts           = 512
	maxBankRedirects       = 5
	bankBundleTimeout      = 20 * time.Second
	bankChunkTimeout       = 120 * time.Second
)

var bankChunkName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type bankResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

type bankFile struct {
	Parts  []string `json:"parts"`
	SHA256 string   `json:"sha256"`
}

type bankBundle struct {
	BuiltAt        string              `json:"built_at"`
	Models         []map[string]any    `json:"models"`
	Schema         any                 `json:"schema"`
	DetectorSchema any                 `json:"detector_schema"`
	Files          map[string]bankFile `json:"files"`
}

type bankCache struct {
	detector *lmfpd.Detector
	bundle   []byte
	data     []byte
	modified time.Time
}

func bankSSRFProtection() *common.SSRFProtection {
	return &common.SSRFProtection{
		AllowPrivateIp:         false,
		DomainFilterMode:       false,
		IpFilterMode:           false,
		AllowedPorts:           []int{80, 443},
		ApplyIPFilterForDomain: true,
	}
}

// validateBankSourceURL checks a configured base URL and resolves it before
// accepting it. The transport repeats the checks at redirect and dial time.
func validateBankSourceURL(ctx context.Context, raw string, protection *common.SSRFProtection, resolver bankResolver) error {
	if err := validateBankSourceSyntax(raw, protection); err != nil {
		return err
	}
	u, _ := url.Parse(raw)
	return validateBankURL(ctx, u, protection, resolver)
}

func validateBankSourceSyntax(raw string, protection *common.SSRFProtection) error {
	if raw == "" {
		return errors.New("empty reference bank URL")
	}
	if protection == nil {
		protection = bankSSRFProtection()
	}
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("reference bank URL must be an absolute HTTP(S) base URL without credentials, query or fragment")
	}
	if u.Scheme != "https" || u.Hostname() == "" {
		return errors.New("reference bank URL must be an absolute HTTPS base URL")
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil {
		return errors.New("reference bank URL has an invalid port")
	}
	if err := protection.ValidateNetworkTarget(u.Hostname(), portNumber); err != nil {
		return err
	}
	return nil
}

func validateBankURL(ctx context.Context, u *url.URL, protection *common.SSRFProtection, resolver bankResolver) error {
	if u == nil || u.User != nil || u.Opaque != "" || u.Hostname() == "" || u.Scheme != "https" {
		return errors.New("reference bank request must use an absolute HTTPS URL without credentials")
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil {
		return errors.New("reference bank URL has an invalid port")
	}
	host := u.Hostname()
	if err := protection.ValidateNetworkTarget(host, portNumber); err != nil {
		return fmt.Errorf("reference bank destination is not allowed: %w", err)
	}
	if ip := net.ParseIP(host); ip != nil {
		return protection.ValidateResolvedIP(host, ip)
	}
	resolved, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("reference bank DNS lookup failed: %w", err)
	}
	if len(resolved) == 0 || len(resolved) > 64 {
		return errors.New("reference bank DNS returned an invalid number of addresses")
	}
	for _, address := range resolved {
		if err := protection.ValidateResolvedIP(host, address.IP); err != nil {
			return fmt.Errorf("reference bank destination is not allowed: %w", err)
		}
	}
	return nil
}

func newBankHTTPClient(protection *common.SSRFProtection, resolver bankResolver, dialContext func(context.Context, string, string) (net.Conn, error), tlsConfig *tls.Config) *http.Client {
	if protection == nil {
		protection = bankSSRFProtection()
	}
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	if dialContext == nil {
		dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		dialContext = dialer.DialContext
	}
	if tlsConfig != nil {
		tlsConfig = tlsConfig.Clone()
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           bankProtectedDialer(resolver, protection, dialContext),
		TLSClientConfig:       tlsConfig,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   2,
		MaxConnsPerHost:       4,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{
		Transport: bankURLGuard{next: transport, protection: protection, resolver: resolver},
		Timeout:   bankChunkTimeout + 5*time.Second,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) > maxBankRedirects {
				return errors.New("reference bank redirect limit exceeded")
			}
			if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && request.URL.Scheme != "https" {
				return errors.New("reference bank redirect cannot downgrade HTTPS")
			}
			return validateBankURL(request.Context(), request.URL, protection, resolver)
		},
	}
}

type bankURLGuard struct {
	next       http.RoundTripper
	protection *common.SSRFProtection
	resolver   bankResolver
}

func (g bankURLGuard) RoundTrip(request *http.Request) (*http.Response, error) {
	if request == nil || request.URL == nil {
		return nil, errors.New("invalid reference bank request")
	}
	if err := validateBankURL(request.Context(), request.URL, g.protection, g.resolver); err != nil {
		return nil, err
	}
	return g.next.RoundTrip(request)
}

func bankProtectedDialer(resolver bankResolver, protection *common.SSRFProtection, dialContext func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, portText, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("invalid reference bank dial address: %w", err)
		}
		port, err := strconv.Atoi(portText)
		if err != nil {
			return nil, errors.New("invalid reference bank port")
		}
		if err := protection.ValidateNetworkTarget(host, port); err != nil {
			return nil, fmt.Errorf("reference bank destination is not allowed: %w", err)
		}
		if ip := net.ParseIP(host); ip != nil {
			if err := protection.ValidateResolvedIP(host, ip); err != nil {
				return nil, err
			}
			return dialContext(ctx, network, net.JoinHostPort(ip.String(), portText))
		}
		resolved, err := resolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("reference bank DNS lookup failed: %w", err)
		}
		if len(resolved) == 0 || len(resolved) > 64 {
			return nil, errors.New("reference bank DNS returned an invalid number of addresses")
		}
		var lastErr error
		for _, address := range resolved {
			ip := address.IP
			if ip == nil || !bankNetworkAllowsIP(network, ip) {
				continue
			}
			if err := protection.ValidateResolvedIP(host, ip); err != nil {
				return nil, fmt.Errorf("reference bank destination is not allowed: %w", err)
			}
			conn, err := dialContext(ctx, network, net.JoinHostPort(ip.String(), portText))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errors.New("reference bank DNS returned no usable addresses")
	}
}

func bankNetworkAllowsIP(network string, ip net.IP) bool {
	switch network {
	case "tcp4":
		return ip.To4() != nil
	case "tcp6":
		return ip.To4() == nil
	default:
		return true
	}
}

// loadBank serves a verified cache unless it has expired, then downloads and
// validates a new bundle under ctx. A stale cache remains usable on failure.
func loadBank(ctx context.Context, sources []string, cachePath string, ttl time.Duration, client *http.Client) (*lmfpd.Detector, error) {
	if ttl == 0 {
		ttl = defaultBankTTL
	}
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o750); err != nil {
		return nil, fmt.Errorf("cannot prepare reference bank cache: %w", err)
	}
	cached, cacheErr := readBankCache(ctx, cachePath)
	if cached != nil && ttl >= 0 && time.Since(cached.modified) < ttl {
		return cached.detector, nil
	}

	var downloadErrs []error
	for _, source := range sources {
		bundle, detectorBytes, err := downloadBank(ctx, source, client)
		if err != nil {
			downloadErrs = append(downloadErrs, fmt.Errorf("source %s: %w", source, err))
			continue
		}
		detector, err := loadDetectorDirectory(ctx, bundle, detectorBytes, cachePath)
		if err != nil {
			downloadErrs = append(downloadErrs, fmt.Errorf("source %s: %w", source, err))
			continue
		}
		if err := writeBankCache(cachePath, bundle, detectorBytes); err != nil {
			return detector, fmt.Errorf("reference bank loaded but its cache could not be saved: %w", err)
		}
		return detector, nil
	}
	if cached != nil {
		return cached.detector, errors.Join(append(downloadErrs, cacheErr)...)
	}
	return nil, errors.Join(append(downloadErrs, cacheErr)...)
}

func downloadBank(ctx context.Context, source string, client *http.Client) ([]byte, []byte, error) {
	bundleURL, err := bankResourceURL(source, "bundle.json")
	if err != nil {
		return nil, nil, err
	}
	bundleBytes, err := fetchBankBytes(ctx, client, bundleURL, maxBankBundleBytes, bankBundleTimeout)
	if err != nil {
		return nil, nil, err
	}
	var bundle bankBundle
	if err := common.Unmarshal(bundleBytes, &bundle); err != nil {
		return nil, nil, fmt.Errorf("invalid reference bank manifest: %w", err)
	}
	if bundle.Schema != lmfpBankDataSchema || bundle.DetectorSchema != lmfpDetectorSchema || bundle.BuiltAt == "" || len(bundle.Models) == 0 || len(bundle.Models) > 100_000 || len(bundle.Files) > 64 {
		return nil, nil, errors.New("reference bank manifest has an unsupported schema or invalid metadata")
	}
	file, ok := bundle.Files["shared_detector.bin"]
	if !ok || len(file.Parts) == 0 || len(file.Parts) > maxBankParts {
		return nil, nil, errors.New("reference bank manifest has no bounded shared detector parts")
	}
	wantHash, err := hex.DecodeString(file.SHA256)
	if err != nil || len(wantHash) != sha256.Size {
		return nil, nil, errors.New("reference bank manifest has an invalid detector checksum")
	}
	compressed := make([]byte, 0, min(maxBankCompressedBytes, len(file.Parts)*64<<10))
	seenParts := make(map[string]struct{}, len(file.Parts))
	for _, part := range file.Parts {
		if !bankChunkName.MatchString(part) || part == "." || part == ".." {
			return nil, nil, errors.New("reference bank manifest has an invalid chunk name")
		}
		if _, duplicate := seenParts[part]; duplicate {
			return nil, nil, errors.New("reference bank manifest repeats a chunk name")
		}
		seenParts[part] = struct{}{}
		chunkURL, err := bankResourceURL(source, "chunks/"+url.PathEscape(part))
		if err != nil {
			return nil, nil, err
		}
		chunk, err := fetchBankBytes(ctx, client, chunkURL, maxBankChunkBytes, bankChunkTimeout)
		if err != nil {
			return nil, nil, err
		}
		if len(compressed)+len(chunk) > maxBankCompressedBytes {
			return nil, nil, errors.New("compressed reference bank exceeds its size limit")
		}
		compressed = append(compressed, chunk...)
	}
	decoder, err := zstd.NewReader(bytes.NewReader(compressed), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(maxBankDetectorBytes), zstd.WithDecoderMaxWindow(maxBankDetectorBytes))
	if err != nil {
		return nil, nil, fmt.Errorf("invalid compressed reference detector: %w", err)
	}
	defer decoder.Close()
	detectorBytes, err := io.ReadAll(io.LimitReader(decoder, maxBankDetectorBytes+1))
	if err != nil {
		return nil, nil, fmt.Errorf("cannot decompress reference detector: %w", err)
	}
	if len(detectorBytes) > maxBankDetectorBytes {
		return nil, nil, errors.New("decompressed reference detector exceeds its size limit")
	}
	gotHash := sha256.Sum256(detectorBytes)
	if !bytes.Equal(gotHash[:], wantHash) {
		return nil, nil, errors.New("reference detector checksum does not match its manifest")
	}
	return bundleBytes, detectorBytes, nil
}

func bankResourceURL(source, relative string) (string, error) {
	base, err := url.Parse(source)
	if err != nil || base == nil {
		return "", errors.New("invalid reference bank source URL")
	}
	resource, err := url.Parse(relative)
	if err != nil {
		return "", errors.New("invalid reference bank resource path")
	}
	return base.ResolveReference(resource).String(), nil
}

func fetchBankBytes(ctx context.Context, client *http.Client, address string, limit int64, timeout time.Duration) ([]byte, error) {
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errors.New("invalid reference bank resource URL")
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("reference bank request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("reference bank returned HTTP %d", response.StatusCode)
	}
	if response.ContentLength > limit {
		return nil, errors.New("reference bank resource exceeds its size limit")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read reference bank resource: %w", err)
	}
	if int64(len(body)) > limit {
		return nil, errors.New("reference bank resource exceeds its size limit")
	}
	return body, nil
}

// readBankCache validates the SDK-compatible cache format before letting the
// lmfpd decoder consume its contents.
func readBankCache(ctx context.Context, cachePath string) (*bankCache, error) {
	info, err := os.Stat(cachePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	maxCacheBytes := int64(4 + maxBankBundleBytes + maxBankDetectorBytes)
	if info.Size() < 4 || info.Size() > maxCacheBytes {
		return nil, errors.New("cached reference bank has an invalid size")
	}
	data, err := os.ReadFile(cachePath)
	if err != nil {
		return nil, err
	}
	bundleLength := int64(binary.LittleEndian.Uint32(data[:4]))
	if bundleLength <= 0 || bundleLength > maxBankBundleBytes || 4+bundleLength > int64(len(data)) {
		return nil, errors.New("cached reference bank has an invalid manifest length")
	}
	bundle := bytes.Clone(data[4 : 4+bundleLength])
	detectorBytes := bytes.Clone(data[4+bundleLength:])
	detector, err := loadDetectorDirectory(ctx, bundle, detectorBytes, cachePath)
	if err != nil {
		return nil, err
	}
	return &bankCache{detector: detector, bundle: bundle, data: data, modified: info.ModTime()}, nil
}

func loadDetectorDirectory(ctx context.Context, bundle, detectorBytes []byte, cachePath string) (*lmfpd.Detector, error) {
	if len(bundle) == 0 || len(bundle) > maxBankBundleBytes || len(detectorBytes) == 0 || len(detectorBytes) > maxBankDetectorBytes {
		return nil, errors.New("reference bank files are outside supported size limits")
	}
	var manifest bankBundle
	if err := common.Unmarshal(bundle, &manifest); err != nil {
		return nil, fmt.Errorf("invalid reference bank manifest: %w", err)
	}
	if len(manifest.Models) == 0 || len(manifest.Models) > 100_000 || manifest.BuiltAt == "" {
		return nil, errors.New("reference bank manifest has invalid model metadata")
	}
	file, ok := manifest.Files["shared_detector.bin"]
	if !ok {
		return nil, errors.New("reference bank manifest does not list shared_detector.bin")
	}
	wantHash, err := hex.DecodeString(file.SHA256)
	if err != nil || len(wantHash) != sha256.Size {
		return nil, errors.New("reference bank manifest has an invalid detector checksum")
	}
	gotHash := sha256.Sum256(detectorBytes)
	if !bytes.Equal(gotHash[:], wantHash) {
		return nil, errors.New("reference detector checksum does not match its manifest")
	}
	directory, err := os.MkdirTemp(filepath.Dir(cachePath), ".lmfpd-verify-")
	if err != nil {
		return nil, fmt.Errorf("cannot prepare reference bank: %w", err)
	}
	defer os.RemoveAll(directory)
	if err := os.WriteFile(filepath.Join(directory, "unified_bank.json"), bundle, 0o600); err != nil {
		return nil, fmt.Errorf("cannot stage reference bank: %w", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "shared_detector.bin"), detectorBytes, 0o600); err != nil {
		return nil, fmt.Errorf("cannot stage reference detector: %w", err)
	}
	detector, err := lmfpd.Load(ctx, lmfpd.LoadOptions{Sources: []string{directory}})
	if err != nil {
		return nil, fmt.Errorf("reference detector validation failed: %w", err)
	}
	return detector, nil
}

func writeBankCache(cachePath string, bundle, detector []byte) error {
	if len(bundle) == 0 || len(bundle) > maxBankBundleBytes || len(detector) == 0 || len(detector) > maxBankDetectorBytes {
		return errors.New("reference bank cache is outside supported size limits")
	}
	directory := filepath.Dir(cachePath)
	if err := os.MkdirAll(directory, 0o750); err != nil {
		return err
	}
	file, err := os.CreateTemp(directory, ".lmfpd-cache-*")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer os.Remove(temporary)
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return err
	}
	var length [4]byte
	binary.LittleEndian.PutUint32(length[:], uint32(len(bundle)))
	if _, err := file.Write(length[:]); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(bundle); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(detector); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporary, cachePath); err != nil {
		return err
	}
	return nil
}
