package domains

import "testing"

func TestNormalizeDomain(t *testing.T) {
	valid := map[string]string{
		"Example.COM.":          "example.com",
		" sub.example.com ":     "sub.example.com",
		"xn--bcher-kva.example": "xn--bcher-kva.example",
	}
	for input, want := range valid {
		got, err := NormalizeDomain(input)
		if err != nil {
			t.Fatalf("NormalizeDomain(%q): %v", input, err)
		}
		if got != want {
			t.Fatalf("NormalizeDomain(%q) = %q, want %q", input, got, want)
		}
	}

	invalid := []string{
		"",
		"example",
		"https://example.com",
		"example.com/path",
		"bad_label.example.com",
		"-bad.example.com",
		"bad-.example.com",
		"127.0.0.1",
	}
	for _, input := range invalid {
		if _, err := NormalizeDomain(input); err == nil {
			t.Fatalf("NormalizeDomain(%q) unexpectedly succeeded", input)
		}
	}
}

func TestNormalizeSubdomain(t *testing.T) {
	valid := map[string]string{
		"":      "",
		"@":     "",
		"Cloud": "cloud",
		"app-1": "app-1",
		"a":     "a",
	}
	for input, want := range valid {
		got, err := NormalizeSubdomain(input)
		if err != nil {
			t.Fatalf("NormalizeSubdomain(%q): %v", input, err)
		}
		if got != want {
			t.Fatalf("NormalizeSubdomain(%q) = %q, want %q", input, got, want)
		}
	}

	invalid := []string{"www", "api", "admin", "a.b", "-app", "app-", "app_1"}
	for _, input := range invalid {
		if _, err := NormalizeSubdomain(input); err == nil {
			t.Fatalf("NormalizeSubdomain(%q) unexpectedly succeeded", input)
		}
	}
}

func TestBuildHostname(t *testing.T) {
	hostname, err := BuildHostname("example.com", "cloud")
	if err != nil {
		t.Fatal(err)
	}
	if hostname != "cloud.example.com" {
		t.Fatalf("hostname = %q", hostname)
	}
	apex, err := BuildHostname("example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	if apex != "example.com" {
		t.Fatalf("apex = %q", apex)
	}
}
