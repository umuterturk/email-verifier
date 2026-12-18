package acceptance

import "net"

// acceptanceDNSResolver supplies fixed DNS responses at the application's
// resolver boundary. The real validator still interprets the DNS records
// (including the null MX sentinel), rather than receiving precomputed outcomes.
type acceptanceDNSResolver struct{}

func (acceptanceDNSResolver) LookupHost(domain string) ([]string, error) {
	switch domain {
	case "example.com", "valid.example.com", "nullmx.example.com", "nomx.example.com":
		return []string{"192.0.2.1"}, nil
	default:
		return nil, &net.DNSError{Err: "no such host", Name: domain, IsNotFound: true}
	}
}

func (acceptanceDNSResolver) LookupMX(domain string) ([]*net.MX, error) {
	switch domain {
	case "valid.example.com", "mx-only.example.com":
		return []*net.MX{{Host: "mail.example.com.", Pref: 10}}, nil
	case "example.com", "nullmx.example.com":
		return []*net.MX{{Host: ".", Pref: 0}}, nil
	case "nomx.example.com":
		return nil, nil // Existing domain, no MX records.
	default:
		return nil, &net.DNSError{Err: "no such host", Name: domain, IsNotFound: true}
	}
}
