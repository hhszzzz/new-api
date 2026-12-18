package modellab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fixedBankResolver map[string][]net.IPAddr

func (r fixedBankResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	addresses, ok := r[host]
	if !ok {
		return nil, &net.DNSError{Err: "not found", Name: host}
	}
	return addresses, nil
}

func bankTestProtection(port int) *common.SSRFProtection {
	return &common.SSRFProtection{
		AllowPrivateIp:         false,
		DomainFilterMode:       false,
		IpFilterMode:           false,
		AllowedPorts:           []int{port},
		ApplyIPFilterForDomain: true,
	}
}

func bankTestDialer(server *httptest.Server) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: time.Second}
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, server.Listener.Addr().String())
	}
}

func bankTestAddress(t *testing.T, server *httptest.Server, scheme string) (string, int) {
	t.Helper()
	_, portText, err := net.SplitHostPort(server.Listener.Addr().String())
	require.NoError(t, err)
	port, err := strconv.Atoi(portText)
	require.NoError(t, err)
	return scheme + "://bank.test:" + portText, port
}

func TestBankHTTPClientPinsPublicDNSAndRejectsPrivateRedirect(t *testing.T) {
	var privateRequests atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/private" {
			privateRequests.Add(1)
		}
		if request.URL.Path == "/redirect" {
			http.Redirect(writer, request, "https://127.0.0.1:"+request.URL.Query().Get("port")+"/private", http.StatusFound)
			return
		}
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("ok"))
	}))
	defer server.Close()
	base, port := bankTestAddress(t, server, "https")
	resolver := fixedBankResolver{"bank.test": {{IP: net.ParseIP("8.8.8.8")}}}
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	client := newBankHTTPClient(bankTestProtection(port), resolver, bankTestDialer(server), &tls.Config{
		RootCAs:    pool,
		ServerName: server.Certificate().DNSNames[0],
	})

	response, err := client.Get(base + "/redirect?port=" + strconv.Itoa(port))
	require.Error(t, err)
	if response != nil {
		_ = response.Body.Close()
	}
	assert.Zero(t, privateRequests.Load(), "a redirect to a private IP must be rejected before it is sent")

	request, err := http.NewRequest(http.MethodGet, "https://bank.test:"+strconv.Itoa(port)+"/ok", nil)
	require.NoError(t, err)
	response, err = client.Do(request)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, response.StatusCode)
	assert.NoError(t, response.Body.Close())
}

func TestBankHTTPClientVerifiesTLSAndRejectsDowngrade(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		_, port, _ := net.SplitHostPort(request.Host)
		http.Redirect(writer, request, "http://127.0.0.1:"+port+"/downgraded", http.StatusFound)
	}))
	defer server.Close()
	_, port := bankTestAddress(t, server, "https")
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	privateProtection := bankTestProtection(port)
	privateProtection.AllowPrivateIp = true
	client := newBankHTTPClient(privateProtection, net.DefaultResolver, nil, &tls.Config{RootCAs: pool})
	response, err := client.Get(server.URL + "/redirect")
	require.Error(t, err)
	if response != nil {
		_ = response.Body.Close()
	}
	assert.EqualValues(t, 1, requests.Load(), "the verified TLS response may redirect, but the HTTP downgrade must not be requested")

	withoutCA := newBankHTTPClient(privateProtection, net.DefaultResolver, nil, nil)
	_, err = withoutCA.Get(server.URL + "/redirect")
	assert.Error(t, err, "the default client must reject a self-signed CA")
}

func TestDownloadBankVerifiesManifestChecksumAndSafeChunkNames(t *testing.T) {
	detectorData := []byte("bounded but not an lmfp detector")
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	require.NoError(t, err)
	compressed := encoder.EncodeAll(detectorData, nil)
	encoder.Close()
	checksum := sha256.Sum256(detectorData)
	manifest := map[string]any{
		"built_at":        "test",
		"schema":          lmfpBankDataSchema,
		"detector_schema": lmfpDetectorSchema,
		"models":          []any{map[string]any{"id": "test"}},
		"files": map[string]any{
			"shared_detector.bin": map[string]any{
				"parts":  []string{"part-1.zst"},
				"sha256": hex.EncodeToString(checksum[:]),
			},
		},
	}
	manifestBytes, err := common.Marshal(manifest)
	require.NoError(t, err)
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/mirror/bundle.json":
			_, _ = writer.Write(manifestBytes)
		case "/mirror/chunks/part-1.zst":
			_, _ = writer.Write(compressed)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	base, port := bankTestAddress(t, server, "https")
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	client := newBankHTTPClient(
		bankTestProtection(port),
		fixedBankResolver{"bank.test": {{IP: net.ParseIP("8.8.8.8")}}},
		bankTestDialer(server),
		&tls.Config{RootCAs: pool, ServerName: server.Certificate().DNSNames[0]},
	)
	bundle, decoded, err := downloadBank(context.Background(), base+"/mirror/", client)
	require.NoError(t, err)
	assert.Equal(t, manifestBytes, bundle)
	assert.Equal(t, detectorData, decoded)

	badManifest := map[string]any{
		"built_at":        "test",
		"schema":          lmfpBankDataSchema,
		"detector_schema": lmfpDetectorSchema,
		"models":          []any{map[string]any{"id": "test"}},
		"files": map[string]any{
			"shared_detector.bin": map[string]any{"parts": []string{"../escape"}, "sha256": hex.EncodeToString(checksum[:])},
		},
	}
	badBytes, err := common.Marshal(badManifest)
	require.NoError(t, err)
	badServer := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/mirror/bundle.json" {
			_, _ = writer.Write(badBytes)
			return
		}
		_, _ = writer.Write(compressed)
	}))
	defer badServer.Close()
	badBase, badPort := bankTestAddress(t, badServer, "https")
	badPool := x509.NewCertPool()
	badPool.AddCert(badServer.Certificate())
	badClient := newBankHTTPClient(
		bankTestProtection(badPort),
		fixedBankResolver{"bank.test": {{IP: net.ParseIP("8.8.8.8")}}},
		bankTestDialer(badServer),
		&tls.Config{RootCAs: badPool, ServerName: badServer.Certificate().DNSNames[0]},
	)
	_, _, err = downloadBank(context.Background(), badBase+"/mirror/", badClient)
	assert.ErrorContains(t, err, "invalid chunk name")
}

func TestBankCacheReplacementIsAtomicAndContextCancelsFetch(t *testing.T) {
	directory := t.TempDir()
	cachePath := filepath.Join(directory, "data.bin")
	payloads := [][]byte{[]byte("bundle-one"), []byte("bundle-two")}
	var group sync.WaitGroup
	for _, payload := range payloads {
		payload := payload
		group.Go(func() {
			_ = writeBankCache(cachePath, payload, []byte("detector"))
		})
	}
	group.Wait()
	data, err := os.ReadFile(cachePath)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(data), 4)
	length := int(binary.LittleEndian.Uint32(data[:4]))
	require.LessOrEqual(t, 4+length, len(data))
	assert.True(t, bytes.Equal(data[4:4+length], payloads[0]) || bytes.Equal(data[4:4+length], payloads[1]))

	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = fetchBankBytes(ctx, server.Client(), server.URL, 16, time.Second)
	assert.Error(t, err)
	assert.Zero(t, requests.Load(), "canceled request contexts must stop reference-bank fetches")
}
