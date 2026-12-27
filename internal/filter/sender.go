package filter

import( 
  "strings"
)

type Headers interface {
	Sender() (name, addr string, err error)
	Values(name string) []string
}

const trustedAuthserv = "mx.google.com"

func SentBy(h Headers, domain string) bool {
	_, addr, err := h.Sender()
	if err != nil {
		return false
	}
	domain = strings.ToLower(domain)
	return domainOf(addr) == domain && dkimPassed(h.Values("Authentication-Results"), domain)
}

func dkimPassed(values []string, domain string) bool {
	if len(values) == 0 {
		return false
	}
	parts := strings.Split(stripComments(values[0]), ";")
	if id := strings.Fields(parts[0]); len(id) == 0 || !strings.EqualFold(id[0], trustedAuthserv) {
		return false
	}
	for _, part := range parts[1:] {
		fields := strings.Fields(part)
		if len(fields) == 0 || !strings.EqualFold(fields[0], "dkim=pass") {
			continue
		}
		for _, f := range fields[1:] {
			key, val, ok := strings.Cut(f, "=")
			if !ok {
				continue
			}
			switch strings.ToLower(key) {
			case "header.i", "header.d":
				if domainOf(val) == domain {
					return true
				}
			}
		}
	}
	return false
}

func domainOf(s string) string {
	if i := strings.LastIndexByte(s, '@'); i >= 0 {
		s = s[i+1:]
	}
	return strings.ToLower(s)
}

func stripComments(s string) string {
	var b strings.Builder
	depth := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case depth > 0 && c == '\\':
			i++
		case c == '(':
			depth++
		case c == ')' && depth > 0:
			depth--
		case depth == 0:
			b.WriteByte(c)
		}
	}
	return b.String()
}
