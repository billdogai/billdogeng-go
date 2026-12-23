package billdogeng

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func dispatchOnce(t *testing.T, opts Options, handler stubHandler) (int, error) {
	t.Helper()
	stub := startStub(handler)
	defer stub.close()
	opts.Host = stub.URL
	bd, err := New("bd_test_x", opts)
	if err != nil {
		t.Fatal(err)
	}
	defer bd.Shutdown()
	_, err = bd.Messaging.Dispatch(context.Background(), DispatchParams{ProjectID: "p", Channel: "push", AccessToken: "jwt"})
	return len(stub.requestsForPath("/messaging-dispatch")), err
}

// After a timeout or a 5xx some people may already have the message.
func TestDispatchIsNotRepeatedAfterAmbiguousFailure(t *testing.T) {
	for name, handler := range map[string]stubHandler{
		"timeout": func(_ capturedRequest, w http.ResponseWriter, _ int) { time.Sleep(400 * time.Millisecond) },
		"500":     func(_ capturedRequest, w http.ResponseWriter, _ int) { sendRaw(w, nil, 500) },
	} {
		t.Run(name, func(t *testing.T) {
			n, err := dispatchOnce(t, Options{RequestTimeoutMs: 200, MaxRetries: 1}, handler)
			if n != 1 || err == nil {
				t.Errorf("sent %d times, err = %v; want once and an error", n, err)
			}
		})
	}
}

func TestDispatchIsRetriedAfter429(t *testing.T) {
	n, err := dispatchOnce(t, Options{MaxRetries: 1}, func(_ capturedRequest, w http.ResponseWriter, hits int) {
		if hits == 0 {
			sendRaw(w, nil, 429)
			return
		}
		sendEnvelope(w, map[string]int{"sent": 1}, 200)
	})
	if n != 2 || err != nil {
		t.Errorf("sent %d times, err = %v; want 2 and no error", n, err)
	}
}

func TestMaxRetries(t *testing.T) {
	for set, want := range map[int]int{0: 3, 5: 5, -1: 0} {
		if got := resolveOptions(Options{MaxRetries: set}).MaxRetries; got != want {
			t.Errorf("MaxRetries %d resolves to %d, want %d", set, got, want)
		}
	}
}

func TestSurveySubmitIsRecordedOnce(t *testing.T) {
	ctx := context.Background()
	stub := startStub(func(_ capturedRequest, w http.ResponseWriter, hits int) {
		if hits == 0 {
			sendRaw(w, nil, 503)
			return
		}
		sendEnvelope(w, map[string]string{}, 200)
	})
	defer stub.close()
	bd, _ := New("bd_test_x", Options{Host: stub.URL, MaxRetries: 1})
	defer bd.Shutdown()
	for _, sctx := range []*SurveyContext{nil, nil, {RespondentID: "r"}, {IdempotencyKey: "mine"}} {
		if err := bd.Surveys.Submit(ctx, "s", []SurveyAnswer{}, sctx, nil); err != nil {
			t.Fatal(err)
		}
	}
	var keys []interface{}
	for _, r := range stub.requestsForPath("/bdsurvey-submit") {
		keys = append(keys, r.Body["idempotency_key"])
	}
	// The first call was retried once, so requests 0 and 1 are the same response.
	if len(keys) != 5 || keys[0] == nil || keys[0] != keys[1] || keys[2] == keys[0] || keys[3] != nil || keys[4] != "mine" {
		t.Errorf("idempotency keys = %v", keys)
	}
}
