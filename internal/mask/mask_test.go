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
