package pluginkit

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"golang.org/x/net/http/httpguts"
)

// ValidateRequestURL prevents plugins from directing a channel credential to
// hosts other than the configured base URL or an administrator-approved host.
func ValidateRequestURL(requestURL, baseURL string, allowedHosts []string) error {
	request, err := url.Parse(requestURL)
	if err != nil || (strings.ToLower(request.Scheme) != "http" && strings.ToLower(request.Scheme) != "https") || request.Host == "" || request.User != nil {
		return fmt.Errorf("plugin request URL must be an absolute http(s) URL without credentials")
	}
	base, err := url.Parse(baseURL)
	if err != nil || (strings.ToLower(base.Scheme) != "http" && strings.ToLower(base.Scheme) != "https") || base.Host == "" {
		return fmt.Errorf("channel base URL is invalid")
	}
	if canonicalHostname(request) == canonicalHostname(base) && strings.EqualFold(base.Scheme, "https") && !strings.EqualFold(request.Scheme, "https") {
		return fmt.Errorf("plugin request URL must not downgrade the channel base URL from https to http")
	}
	if canonicalHost(request) == canonicalHost(base) {
		return nil
	}
	if hostAllowed(request, allowedHosts) {
		return nil
	}
	return fmt.Errorf("plugin request host %q is not allowed", request.Host)
}

// ValidateServiceURL checks a utils.fetch URL of a hook that runs without a
// channel: its host must be one of hosts, each `host` or `host:port`.
func ValidateServiceURL(requestURL string, hosts []string) error {
	request, err := url.Parse(requestURL)
	if err != nil || (strings.ToLower(request.Scheme) != "http" && strings.ToLower(request.Scheme) != "https") || request.Host == "" || request.User != nil {
		return fmt.Errorf("plugin request URL must be an absolute http(s) URL without credentials")
	}
	if hostAllowed(request, hosts) {
		return nil
	}
	return fmt.Errorf("plugin request host %q is not allowed", request.Host)
}

func hostAllowed(request *url.URL, allowedHosts []string) bool {
	requestHost := canonicalHost(request)
	for _, allowed := range allowedHosts {
		// Parse with the request scheme so "host:443" matches an https request
		// the same way an explicit default port on the request URL does.
		allowedURL, parseErr := url.Parse(strings.ToLower(request.Scheme) + "://" + strings.TrimSpace(allowed))
		if parseErr == nil && requestHost == canonicalHost(allowedURL) {
			return true
		}
	}
	return false
}

// ValidateRequestHeaders rejects plugin-chosen headers that the host
// transport owns or that change how a request is framed or proxied, and
// bounds their number and size.
func ValidateRequestHeaders(headers map[string]string) error {
	if len(headers) > 64 {
		return fmt.Errorf("at most 64 request headers are allowed")
	}
	seen := make(map[string]struct{}, len(headers))
	for name, value := range headers {
		if name != strings.TrimSpace(name) {
			return fmt.Errorf("request header name %q is invalid", name)
		}
		if !httpguts.ValidHeaderFieldName(name) {
			return fmt.Errorf("request header name %q is invalid", name)
		}
		canonical := strings.ToLower(name)
		if _, exists := seen[canonical]; exists {
			return fmt.Errorf("request header %q is duplicated with different casing", name)
		}
		seen[canonical] = struct{}{}
		if !httpguts.ValidHeaderFieldValue(value) || len(value) > 8192 {
			return fmt.Errorf("request header %q has an invalid or oversized value", name)
		}
		switch strings.ToLower(name) {
		case "host", "content-length", "accept-encoding", "connection", "proxy-connection", "keep-alive",
			"proxy-authorization", "te", "trailer", "transfer-encoding", "upgrade":
			return fmt.Errorf("request header %q is not allowed", name)
		}
	}
	return nil
}

func canonicalHost(value *url.URL) string {
	host := canonicalHostname(value)
	port := value.Port()
	scheme := strings.ToLower(value.Scheme)
	if port == "" || port == "80" && scheme == "http" || port == "443" && scheme == "https" {
		return host
	}
	return net.JoinHostPort(host, port)
}

func canonicalHostname(value *url.URL) string {
	return strings.TrimSuffix(strings.ToLower(value.Hostname()), ".")
}
