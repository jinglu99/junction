package mask

import "testing"

func TestURL(t *testing.T) {
	tests := []struct{ in, want string }{
		{"https://example.com/api/v1/client/subscribe?token=abcdef123456", "https://example.com/****3456"},
		{"http://1.2.3.4:8080/sub/0123456789", "http://1.2.3.4:8080/****6789"},
		{"https://example.com/s?t=1", "https://example.com/****"},
		{"https://example.com", "https://example.com/****"},
		{"not a url but long", "****long"},
		{"short", "****"},
		{"://bad", "****"},
	}
	for _, tt := range tests {
		if got := URL(tt.in); got != tt.want {
			t.Errorf("URL(%q) = %q，期望 %q", tt.in, got, tt.want)
		}
	}
}

func TestSecret(t *testing.T) {
	if got := Secret("s3cret"); got != Hidden {
		t.Errorf("Secret = %q", got)
	}
}

func TestToken(t *testing.T) {
	tests := []struct{ in, want string }{
		{"k7Qe2xV9mTzR4pLa8sWc1nYb6uHd3gJf", "k7Qe…3gJf"},
		{"0123456789ab", "0123…89ab"},
		{"short-token", "****"},
		{"", "****"},
	}
	for _, tt := range tests {
		if got := Token(tt.in); got != tt.want {
			t.Errorf("Token(%q) = %q，期望 %q", tt.in, got, tt.want)
		}
	}
}
