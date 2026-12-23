# billdogeng-go

[![Docs](https://img.shields.io/badge/docs-server%20SDKs-black)](https://billdog.io/docs/server-sdk)

Official **BilldogEng** server SDK for Go — the engagement suite for server-side
use: Analytics, Feature Flags (remote + local evaluation), Surveys (data API),
Messaging dispatch, LLM observability, and BillDog Auth session-token verification.

Part of [BillDog](https://billdog.io). It has the same wire format and method
surface as the [Node SDK](https://www.npmjs.com/package/billdogeng-node) and every
other BillDog server SDK, so events and flags behave identically across languages.
Full guide: [billdog.io/docs/server-sdk](https://billdog.io/docs/server-sdk).

## Install

```sh
go get github.com/billdogai/billdogeng-go@v1.2.1-beta.2
```

```go
import billdogeng "github.com/billdogai/billdogeng-go"
```

## Quickstart

```go
package main

import (
	"context"
	"log"

	billdogeng "github.com/billdogai/billdogeng-go"
)

func main() {
	// One client per process
	client, err := billdogeng.New("bd_secret_test_xxx", billdogeng.Options{
		LocalEvaluation: true, // evaluate feature flags in this process
		// Attach every event to its user
		BeforeSend: func(event billdogeng.WireEvent) *billdogeng.WireEvent {
			if event.EventName != "$groupidentify" {
				event.Properties["$user_id"] = event.UserID
			}
			return &event
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	// When the process exits: send the queue and stop the timer
	defer func() {
		if err := client.Shutdown(); err != nil {
			log.Println("BillDog events not sent:", err)
		}
	}()

	// Analytics: queued, then sent in batches (4th argument: groups)
	client.Capture("user-123", "order_shipped", billdogeng.Properties{"items_count": 3}, nil)
	client.Capture("user-123", "project_created", nil, billdogeng.Groups{"company": "acme"})
	client.SetPersonProperties("user-123", billdogeng.PersonPropertyOps{
		Set: billdogeng.Properties{"plan": "pro"},
	})

	// Feature flags: pass what the flag's conditions use, the same on every read
	ctx := context.Background()
	opts := &billdogeng.FlagEvalOptions{
		Country:          "US",
		PersonProperties: billdogeng.Properties{"plan": "pro"},
	}
	on, err := client.IsFeatureEnabled(ctx, "new_checkout", "user-123", opts)
	if err != nil {
		on = false // BillDog could not be reached: treat the flag as off
	}
	if on {
		variant, _ := client.GetFeatureFlag(ctx, "new_checkout", "user-123", opts)
		log.Println("variant:", variant)
	}
}
```

Before you rely on it:

- **Keep the before-send hook.** On 1.2.1-beta.1 and earlier it is what attaches an
  event to its user. Without it, events are stored with no customer.
- **User ID:** pass the same ID your app passes to `logIn`. An ID BillDog has not
  seen creates a customer, unless it is a UUID: log that user in from the app
  first, or the event has no customer.
- **User properties:** save them with `SetPersonProperties()`. It reports no error, and `Flush()`
  does not wait for it. In a script that exits right away, or when a value must
  be saved, call `POST /v1/user-properties` and check the answer.
- **`Identify()` and `GroupIdentify()` only record an event**; they save no
  properties. `Alias()` moves no purchases or entitlements.
- **Consent:** if **Require consent (server-enforced)** is on in Project Settings →
  Privacy (the default for EU projects), BillDog drops the events, user properties
  and survey answers this SDK sends, and the call still succeeds. Only events with
  purchase, subscription or entitlement in the name are kept. See
  [the guide](https://billdog.io/docs/server-sdk), section 3.
- **Flags that BillDog evaluates** (local evaluation off, or a condition on a
  segment, cohort, survey answer, past event or group property): on 1.2.1-beta.1
  and earlier they read as `true` instead of the variant key and have no variant
  payload, and the country, platform and version options are not sent.

## Surveys (data API)

Survey, question and choice ids are UUIDs. `Surveys.List()` returns the survey's;
`Surveys.Fetch()` returns the others, in `pages[].questions[]`. Name the customer on
every call, or the response stays anonymous. An idempotency key is optional; use a
new one for each response, because BillDog drops the answers of a second response
that reuses one.

```go
func submitSurvey(ctx context.Context, client *billdogeng.Client) error {
	start, err := client.Surveys.Start(ctx, "survey-uuid", &billdogeng.SurveyContext{CustomerID: "user-123"})
	if err != nil {
		return err
	}
	return client.Surveys.Submit(ctx, "survey-uuid", []billdogeng.SurveyAnswer{
		{QuestionID: "question-uuid", AnswerText: "great"},
	}, &billdogeng.SurveyContext{CustomerID: "user-123", RespondentID: start.RespondentID}, nil)
}
```

## Messaging dispatch

Send a push, email, SMS or in-app message from a script that a person runs. The call
does not use the API key: it takes the dashboard session JWT of a project owner,
admin or developer, and that token expires. For automatic messages, build a journey
in the dashboard.

- **There is no sandbox for this call.** It messages the project's real subscribers,
  also from a `bd_secret_test_` client. Try it on yourself first: in Messaging →
  Subscribers, click the send icon on your row and copy the value under
  **Subscriber IDs**.
- **Do not use 1.2.1-beta.1 or earlier for it.** There, `Messaging.Dispatch` gives up
  after 10 seconds and repeats the call up to three times. The message still goes out
  once, but you get an error while it may still be going out. Those retries can't be
  turned off, so send one plain request, as below.
- **After a timeout, a network error or a 5xx, do not send it again.** Some people
  may already have the message. Check Messaging → Messages first.
- **Always set the targeting.** Without it the message goes to everyone.

```go
import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"
)

func sendMessage() {
	body, _ := json.Marshal(map[string]any{
		"action":     "send",
		"project_id": "project-uuid",
		"channel":    "push", // push | email | sms | in-app | live-activity
		"content":    map[string]any{"title": "Hi", "body": "There"},
		"targeting":  map[string]any{"type": "individual", "subscriberIds": []string{"your-own-subscriber-uuid"}},
		"scheduling": map[string]any{"deliveryType": "immediate"},
	})
	req, err := http.NewRequest("POST", "https://api.billdog.io/v1/messaging-dispatch", bytes.NewReader(body))
	if err != nil {
		log.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+os.Getenv("BILLDOG_ACCESS_TOKEN")) // dashboard session JWT

	resp, err := (&http.Client{Timeout: 160 * time.Second}).Do(req)
	if err != nil {
		// It may have been delivered. Check Messaging → Messages; do not send it again.
		log.Fatal("dispatch result unknown: ", err)
	}
	defer resp.Body.Close()
	log.Println("dispatch answered", resp.Status) // 4xx: refused. 5xx: it may have been delivered
}
```

## LLM observability

Record a trace after you have answered your user: the call waits for an answer,
retries and can fail. BillDog stores the input and output text in full, so remove
personal data first. Neither may be empty, and the whole trace must stay under 64 KB.

```go
// In a goroutine: your response does not wait for it
go func() {
	err := client.CaptureTrace(context.Background(), billdogeng.LlmTraceParams{
		TraceID: "t-1", SpanID: "s-1", Model: "claude-opus-4-8",
		InputText: "prompt", OutputText: "completion",
		PromptTokens: 10, CompletionTokens: 5, DurationMs: 123, CostUsd: 0.002,
	}, nil)
	if err != nil {
		log.Println("LLM trace not saved:", err)
	}
}()
```

## Verifying webhooks

Check each delivery before you act on it.
Pass the raw request body exactly as it arrived (parsing and re-encoding it changes
the bytes), the request headers and the endpoint's signing secret (`whsec_…`). It
returns false for a wrong signature and for a delivery more than 5 minutes from now,
so a captured request can't be replayed later. While a secret is being rotated, each
delivery is signed with both secrets and either one passes.

```go
body, _ := io.ReadAll(r.Body)
if !billdogeng.VerifyWebhook(body, r.Header, os.Getenv("BILLDOG_WEBHOOK_SECRET")) {
	http.Error(w, "bad signature", http.StatusBadRequest)
	return
}
```

## Configuration (`Options`)

| Field              | Default                       | Description                                          |
| ------------------ | ----------------------------- | ---------------------------------------------------- |
| `Host`             | `https://api.billdog.io/v1`   | Base URL for all requests.                           |
| `FlushAt`          | `20`                          | Batch size that triggers an auto-flush.              |
| `FlushIntervalMs`  | `10000`                       | Background flush cadence (ms).                       |
| `MaxQueueSize`     | `1000`                        | Max queued events before oldest are dropped.         |
| `Gzip`             | `true`                        | Gzip large request bodies. Use `Options{}.WithGzip(false)` to disable. |
| `LocalEvaluation`  | `false`                       | Enable local (server-side) feature-flag evaluation.  |
| `RequestTimeoutMs` | `10000`                       | Per-request timeout (ms).                            |
| `MaxRetries`       | `3`                           | Retry attempts for 408 / 429 / 5xx / network errors. `0` means the default, 3; `-1` turns retries off. A retry waits the server's `Retry-After` (60 s at most; a longer one ends the retries). |
| `EnableLogging`    | `false`                       | Verbose diagnostics to stderr.                       |

Auth: every request sends `X-BillDog-API-Key: <apiKey>` (`bd_secret_test_…` sandbox /
`bd_secret_live_…` production), except messaging-dispatch, which uses a Bearer JWT.

## Quota limits (`quota_limited`)

Ingestion answers an exhausted allowance with **HTTP 200** and a top-level
`quota_limited` array naming the drained meters — never an error status — so a
customer's app is never broken by their BillDog meter filling up. The data is
NOT stored, so the SDK does not treat that 200 as success:

- `Flush()` returns an error matching `errors.Is(err, ErrQuotaLimited)`; the
  refused batch is dropped, not re-queued (the server would refuse it again).
- Flushing suspends and `Capture`/`Identify`/`GroupIdentify`/`Alias` become
  no-ops, so a long-running process cannot grow a queue that can never drain.
- The reason — the server's own message — is logged ONCE at warn level,
  regardless of `EnableLogging`. It is the only signal that the pipeline is dark.
- After 15 minutes one probe flush re-tests the meter, since an allowance resets
  monthly and a plan can be upgraded at any time. On success the SDK resumes and
  logs the recovery once; otherwise it stays dark for another 15 minutes.

## Feature-flag local evaluation

With `LocalEvaluation: true` the SDK fetches flag definitions once from
`POST /feature-flag-definitions`, caches them (5-minute TTL), and evaluates each
flag deterministically:

1. Missing/inactive → `false`.
2. The flag's `targeting_rule` must match, else `false`. It arrives in the ONE
   canonical audience DSL (`{status, enabled, start_date, end_date, segment_ids,
   conditions: {logic, rules}}`) and is resolved locally by
   `EvaluateTargetingRule` in `targeting.go` — AND/OR, date windows, rule status,
   the full operator set and **group membership** all resolve with no server
   round-trip. Context comes from `FlagEvalOptions` (`Groups`, `PersonProperties`,
   `Country`, `Platform`, `AppVersion`, `SdkVersion`, `ExperimentVariants`);
   `Country`/`Platform`/`AppVersion`/`SdkVersion` fall back to a same-named person
   property.
3. `bucket = murmurhash3("flag:{key}:{distinctId}") % 100`; ON iff `bucket < rollout_percentage`.
4. Multivariate: walk `variants` by cumulative rollout against an INDEPENDENT hash,
   `murmurhash3("flag-variant:{key}:{distinctId}") % 100` — not the rollout bucket.

DB-backed conditions (`segment`, `cohort`, `survey_answer`,
`event_fired_in_window`, `group_property`) cannot be answered in-process. The
backend marks such flags `requires_server_evaluation`; if one still reaches the
local evaluator it goes **COLD** (`EvaluateLocally` returns `cold == true`) and the
SDK asks the server rather than guessing — a COLD verdict is never collapsed into
`false`. `GetAllFlags` batches every server-needing flag into ONE request.

The `Murmurhash3` (32-bit, seed 0, UTF-8 bytes) function is identical to the
web / iOS / Android implementations, so a user is deterministically in or out of
a rollout regardless of which platform evaluates the flag.

## Testing

```sh
go test ./... -count=1
```

Covered: batching (10 captures → 1 POST of 10 events), identify/group/alias event
shapes, the 12 canonical murmurhash3 vectors + rollout/targeting/multivariate
evaluation, 503-then-200 retry with backoff against a local stub server, and the
survey round-trip + messaging/LLM payload shapes.

Two conformance suites pin this SDK to the BACKEND (never to a sibling SDK — nine
hand-ports of the murmur hash once all agreed with each other and all disagreed
with the server):

- `conformance_test.go` → `tests/fixtures/flag-bucketing.json` (rollout + variant bucketing)
- `targeting_conformance_test.go` → `tests/fixtures/flag-targeting.json` (rule × context vectors,
  the COLD contract, and local group membership)

## BillDog Auth

`auth.VerifyToken(token, auth.VerifyOptions{ProjectID: "…"})`, in the package
`github.com/billdogai/billdogeng-go/auth`, checks a session token's signature
locally and returns its claims. `Environment` defaults to `"production"`. Copy the
full example from the [Server SDK guide, section 8](https://billdog.io/docs/server-sdk).
It handles these cases:

- **No signing keys.** The SDK fetches them from BillDog and caches them. A process
  that starts while BillDog is unreachable fails with code `jwks_unavailable`: answer
  503, not 401.
- **Two-factor not set up yet** (`sts: "pending"`). `VerifyToken` refuses that token
  with code `session_not_active`. Versions 1.2.1-beta.1 and earlier accept that token:
  there, also check `claims.Sts == "active"`.
- **A cut entitlement list.** `auth.HasEntitlement(claims, "pro")` looks only in the
  token's list, which holds at most 64 entries. When it returns `false`, check
  `auth.EntitlementsComplete(claims)`; if that is `false` too, `auth.Introspect` has
  the full list.
- **A signed-out session.** A token lasts 90 seconds, and the SDK allows 60 more for
  clock differences, so the old token can pass for up to about 150 seconds.
  `auth.Introspect(token, apiKey, "")` tells you whether the session is live *right
  now*. It answers `Active: true` for a pending session too, so check `Claims.Sts`.
- **The `auth.Introspect` limit.** BillDog accepts 600 calls a minute for each
  token, then answers 429, so don't call it on every request. A 429, a 5xx or a
  network error means "could not check": answer 503, not 401.

## Documentation and resources

- [Server SDK guide](https://billdog.io/docs/server-sdk) — all languages, configuration and quotas
- [Feature flags](https://billdog.io/docs/feature-flags) — remote and local evaluation
- [Product analytics](https://billdog.io/docs/product-analytics)
- [Surveys](https://billdog.io/docs/surveys)
- [Messaging](https://billdog.io/docs/messaging)
- [LLM observability](https://billdog.io/docs/llm-observability)
- [REST API reference](https://billdog.io/docs/api-reference)
- [Support](https://billdog.io/support) — questions, bugs and feature requests

## Other BillDog SDKs

| Platform | Package | Docs |
|---|---|---|
| iOS (Swift) | [billdog-ios-spm](https://github.com/billdogai/billdog-ios-spm) | [iOS guide](https://billdog.io/docs/ios) |
| Android (Kotlin) | [billdog-android-full](https://github.com/billdogai/billdog-android-full) · [billdog-android-eng](https://github.com/billdogai/billdog-android-eng) | [Android guide](https://billdog.io/docs/android) |
| React Native · Flutter · Web | npm · pub.dev | [React Native](https://billdog.io/docs/react-native) · [Flutter](https://billdog.io/docs/flutter) · [Web](https://billdog.io/docs/web) |
| Superwall bridge (iOS) | [billdog-ios-superwall](https://github.com/billdogai/billdog-ios-superwall) | [Superwall integration](https://billdog.io/docs/superwall-integration) |
| Server (Go, PHP, Node, Python…) | [billdogeng-go](https://github.com/billdogai/billdogeng-go) · [billdogeng-php](https://github.com/billdogai/billdogeng-php) | [Server SDKs](https://billdog.io/docs/server-sdk) |
| AI coding agents (MCP) | [billdog-mcp](https://github.com/billdogai/billdog-mcp) | [MCP server](https://billdog.io/docs/mcp-server) |

Not sure which one you need? See [choosing an SDK](https://billdog.io/docs/sdk-selection).

## License

MIT
