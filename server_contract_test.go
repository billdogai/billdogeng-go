package billdogeng

// The server-SDK contract shared by all nine BillDog server SDKs
// (native-sdks/_test-fixtures/server): webhook verification (ledger row 65)
// and Retry-After (ledger row 66).

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type webhookContract struct {
	Secret           string `json:"secret"`
	ToleranceSeconds int    `json:"tolerance_seconds"`
	Cases            []struct {
		Name    string            `json:"name"`
		Body    string            `json:"body"`
		Headers map[string]string `json:"headers"`
		Now     int64             `json:"now"`
		Valid   bool              `json:"valid"`
	} `json:"cases"`
}

type retryContract struct {
	MaxWaitSeconds int `json:"max_wait_seconds"`
	BackoffBaseMs  int `json:"backoff_base_ms"`
	Cases          []struct {
		Name       string  `json:"name"`
		RetryAfter *string `json:"retry_after"`
		Attempt    int     `json:"attempt"`
		DelayMs    *int64  `json:"delay_ms"`
	} `json:"cases"`
}

func loadContract(t *testing.T, name string, into interface{}) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "_test-fixtures", "server", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}

func TestServerContractWebhookVerify(t *testing.T) {
	var c webhookContract
	loadContract(t, "webhook_verify.json", &c)
	if WebhookToleranceSeconds != c.ToleranceSeconds {
		t.Fatalf("WebhookToleranceSeconds = %d, contract %d", WebhookToleranceSeconds, c.ToleranceSeconds)
	}
	for _, tc := range c.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			// A hand-built map, as a test or a non-net/http framework would pass it.
			h := http.Header{}
			for k, v := range tc.Headers {
				h[k] = []string{v}
			}
			got := VerifyWebhookWithOptions([]byte(tc.Body), h, c.Secret, WebhookVerifyOptions{Now: time.Unix(tc.Now, 0)})
			if got != tc.Valid {
				t.Fatalf("VerifyWebhook = %v, want %v", got, tc.Valid)
			}
		})
	}
}

func TestServerContractRetryAfter(t *testing.T) {
	var c retryContract
	loadContract(t, "retry_after.json", &c)
	if RetryAfterMaxSeconds != c.MaxWaitSeconds || BackoffBaseMs != c.BackoffBaseMs {
		t.Fatalf("constants %d/%d, contract %d/%d", RetryAfterMaxSeconds, BackoffBaseMs, c.MaxWaitSeconds, c.BackoffBaseMs)
	}
	for _, tc := range c.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			header := ""
			if tc.RetryAfter != nil {
				header = *tc.RetryAfter
			}
			delay, retry := RetryDelay(tc.Attempt, header)
			if tc.DelayMs == nil {
				if retry {
					t.Fatalf("RetryDelay = %s, want stop", delay)
				}
				return
			}
			if !retry || delay != time.Duration(*tc.DelayMs)*time.Millisecond {
				t.Fatalf("RetryDelay = %s,%v, want %dms", delay, retry, *tc.DelayMs)
			}
		})
	}
}

func limited(w http.ResponseWriter, retryAfter string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Retry-After", retryAfter)
	w.WriteHeader(429)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success": false,
		"error":   map[string]interface{}{"code": "RATE_LIMITED", "message": "slow down"},
	})
}

func TestTransportWaitsRetryAfter(t *testing.T) {
	stub := startStub(func(_ capturedRequest, w http.ResponseWriter, hits int) {
		if hits == 0 {
			limited(w, "0")
			return
		}
		sendEnvelope(w, map[string]interface{}{"processed": 1}, 200)
	})
	defer stub.close()
	bd, _ := New("bd_test_x", Options{Host: stub.URL, FlushAt: 100, MaxRetries: 3})
	bd.Capture("user-1", "event", nil, nil)
	started := time.Now()
	if err := bd.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if time.Since(started) > 800*time.Millisecond {
		t.Errorf("waited %s; Retry-After: 0 means at once", time.Since(started))
	}
	if n := len(stub.requestsForPath("/ingest-events")); n != 2 {
		t.Fatalf("ingest attempts = %d, want 2", n)
	}
	_ = bd.Shutdown()
}

func TestTransportStopsOnLongRetryAfter(t *testing.T) {
	stub := startStub(func(_ capturedRequest, w http.ResponseWriter, _ int) { limited(w, "3600") })
	defer stub.close()
	bd, _ := New("bd_test_x", Options{Host: stub.URL, FlushAt: 100, MaxRetries: 3})
	bd.Capture("user-1", "event", nil, nil)
	if err := bd.Flush(); err == nil {
		t.Fatal("flush should return the 429")
	}
	if n := len(stub.requestsForPath("/ingest-events")); n != 1 {
		t.Fatalf("ingest attempts = %d, want 1 (no retry past the cap)", n)
	}
	_ = bd.Shutdown()
}
