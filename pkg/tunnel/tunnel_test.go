package tunnel

import "testing"

func TestParseServeStatusJSON_ServiceMatch(t *testing.T) {
	raw := []byte(`{
		"Services": {
			"svc:ar": {
				"Web": {
					"ar.kamori-nase.ts.net:443": {
						"Handlers": {
							"/": { "Proxy": "http://127.0.0.1:4317" }
						}
					}
				}
			},
			"svc:other": {
				"Web": {
					"other.kamori-nase.ts.net:443": {
						"Handlers": {
							"/": { "Proxy": "http://127.0.0.1:8000" }
						}
					}
				}
			}
		}
	}`)

	st, err := parseServeStatusJSON(raw, "http://127.0.0.1:4317")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !st.Running {
		t.Fatalf("expected running=true")
	}
	if st.URL != "https://ar.kamori-nase.ts.net" {
		t.Fatalf("unexpected URL: %q", st.URL)
	}
	if st.Service != "svc:ar" {
		t.Fatalf("unexpected Service: %q", st.Service)
	}
}

func TestParseServeStatusJSON_NodeWebMatch(t *testing.T) {
	raw := []byte(`{
		"Web": {
			"my-mac.tailnet.ts.net:443": {
				"Handlers": {
					"/": { "Proxy": "http://localhost:4317" }
				}
			}
		}
	}`)

	st, err := parseServeStatusJSON(raw, "127.0.0.1:4317")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !st.Running || st.URL != "https://my-mac.tailnet.ts.net" || st.Service != "" {
		t.Fatalf("unexpected status: %+v", st)
	}
}

func TestParseServeStatusJSON_EmptyOrDifferentPort(t *testing.T) {
	raw := []byte(`{
		"Web": {
			"my-mac.tailnet.ts.net:443": {
				"Handlers": {
					"/": { "Proxy": "http://127.0.0.1:9999" }
				}
			}
		}
	}`)

	st, err := parseServeStatusJSON(raw, "http://127.0.0.1:4317")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if st.Running {
		t.Fatalf("expected running=false for different port, got %+v", st)
	}
}

func TestNormalizeServiceName(t *testing.T) {
	if got := NormalizeServiceName("ar"); got != "svc:ar" {
		t.Fatalf("got %q, want svc:ar", got)
	}
	if got := NormalizeServiceName("svc:ar"); got != "svc:ar" {
		t.Fatalf("got %q, want svc:ar", got)
	}
	if got := NormalizeServiceName("  "); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}
