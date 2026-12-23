package billdogeng

// What the server decides reaches the caller. Mirrors node/test/remote-flags.test.ts.

import (
	"context"
	"net/http"
	"reflect"
	"testing"
)

type obj = map[string]interface{}

func remoteFlagsStub() *stubServer {
	return startStub(func(req capturedRequest, w http.ResponseWriter, _ int) {
		switch req.Path {
		case "/feature-flag-definitions":
			sendEnvelope(w, obj{"flags": []obj{{
				"key": "multi", "active": true, "rollout_percentage": 100, "requires_server_evaluation": true,
				"variants": []obj{
					{"key": "a", "rollout_percentage": 50, "payload": obj{"price": 1}},
					{"key": "b", "rollout_percentage": 50, "payload": obj{"price": 2}},
				},
			}}}, 200)
		case "/experiment-config":
			sendEnvelope(w, obj{
				"feature_flags":       obj{"multi": true, "off": false, "plain": true},
				"feature_flag_values": obj{"multi": "b", "off": false},
			}, 200)
		default:
			sendEnvelope(w, obj{"processed": 1}, 200)
		}
	})
}

func TestRemoteFlagReturnsTheServersVariant(t *testing.T) {
	ctx := context.Background()
	s := remoteFlagsStub()
	defer s.close()
	bd, err := New("bd_test_x", Options{Host: s.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer bd.Shutdown()
	if v, err := bd.GetFeatureFlag(ctx, "multi", "alice", nil); err != nil || v != "b" {
		t.Fatalf("multi = %v (%v), want b", v, err)
	}
	all, err := bd.GetAllFlags(ctx, "alice", nil)
	if want := (map[string]FlagValue{"multi": "b", "off": false, "plain": true}); err != nil || !reflect.DeepEqual(all, want) {
		t.Fatalf("all = %v (%v), want %v", all, err, want)
	}
}

func TestLocalModeMapsTheServersVariantToItsPayload(t *testing.T) {
	s := remoteFlagsStub()
	defer s.close()
	bd, err := New("bd_test_x", Options{Host: s.URL, LocalEvaluation: true})
	if err != nil {
		t.Fatal(err)
	}
	defer bd.Shutdown()
	payload, err := bd.GetFeatureFlagPayload(context.Background(), "multi", "alice", nil)
	if m, _ := payload.(map[string]interface{}); err != nil || m["price"] != float64(2) {
		t.Fatalf("payload = %v (%v), want price 2", payload, err)
	}
}

func TestRemoteFlagSendsCountryPlatformAndVersions(t *testing.T) {
	s := remoteFlagsStub()
	defer s.close()
	bd, err := New("bd_test_x", Options{Host: s.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer bd.Shutdown()
	_, _ = bd.GetFeatureFlag(context.Background(), "multi", "alice", &FlagEvalOptions{
		Country:          "IN",
		PersonProperties: Properties{"country": "US", "platform": "ios", "app_version": 2},
	})
	req, _ := s.findPath("/experiment-config")
	if req.Body["country"] != "IN" || req.Body["platform"] != "ios" {
		t.Fatalf("body = %v", req.Body)
	}
	for _, key := range []string{"app_version", "sdk_version"} {
		if v, sent := req.Body[key]; sent {
			t.Errorf("%s = %v was sent", key, v)
		}
	}
	if groups, ok := req.Body["groups"].(map[string]interface{}); !ok || len(groups) != 0 {
		t.Errorf("groups = %v, want {}", req.Body["groups"])
	}
}
