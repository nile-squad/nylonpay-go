package nylonpay_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	nylonpay "github.com/nile-squad/nylonpay-go"
	"github.com/nile-squad/nylonpay-go/internal/crypto"
)

const (
	metricsKey    = "npk_metrics"
	metricsSecret = "nps_metrics"
)

// metricsWire is what the server sends, amounts as decimal strings.
const metricsWire = `{
	"readAt": "2026-12-27T09:30:00.000Z",
	"wallets": [
		{
			"country": "UG",
			"currency": "UGX",
			"balance": "1250000.0001",
			"netCollected": "5400000",
			"netPaidOut": "3100000",
			"netWithdrawn": "1050000",
			"feesPaid": "162000.5",
			"averageProcessingTimeMs": {"all": 14200, "successful": 12100, "failed": 41000},
			"monthlyLimit": {
				"limit": "10000000",
				"used": "4200000",
				"reached": false,
				"resetsAt": "2026-12-31T21:00:00.000Z"
			},
			"accounts": [
				{
					"id": "7c9e6679-7425-40de-944b-e07fc1f90ae7",
					"name": "Main",
					"status": "active",
					"currency": "UGX",
					"balance": "1250000"
				},
				{
					"id": "16fd2706-8baf-433b-82eb-8c7fada847da",
					"name": "Shop",
					"status": "resting",
					"currency": "UGX",
					"balance": "0.0001"
				}
			]
		},
		{
			"country": "UG",
			"currency": "USD",
			"balance": "18.75",
			"netCollected": "18.75",
			"netPaidOut": "0",
			"netWithdrawn": "0",
			"feesPaid": "0.6",
			"averageProcessingTimeMs": {"all": null, "successful": null, "failed": null},
			"monthlyLimit": null,
			"accounts": []
		}
	]
}`

type sentRequest struct {
	header http.Header
	body   []byte
}

// metricsServer answers with handler and keeps every request it was sent.
func metricsServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, chan sentRequest) {
	t.Helper()
	sent := make(chan sentRequest, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request: %v", err)
		}
		sent <- sentRequest{header: r.Header.Clone(), body: body}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	return server, sent
}

func pointerTo[T any](value T) *T { return &value }

func metricsClient(t *testing.T, cfg nylonpay.MetricsConfig) *nylonpay.MetricsClient {
	t.Helper()
	cfg.APIKey, cfg.APISecret = metricsKey, metricsSecret
	client, err := nylonpay.NewMetricsClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// answerWithMetrics answers the way the backend does: the nonce inside the data,
// all of it signed.
func answerWithMetrics(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var data map[string]any
		if err := json.Unmarshal([]byte(metricsWire), &data); err != nil {
			t.Fatal(err)
		}
		data["_requestNonce"] = r.Header.Get("X-Nylon-Nonce")
		// The keys are plain ASCII, so sorted json.Marshal output is canonical.
		canonical, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		mac := hmac.New(sha256.New, []byte(metricsSecret))
		mac.Write(canonical)
		data["_responseSignature"] = hex.EncodeToString(mac.Sum(nil))
		if err := json.NewEncoder(w).Encode(map[string]any{
			"status": true, "message": "OK", "data": data,
		}); err != nil {
			t.Error(err)
		}
	}
}

func reasonOf(t *testing.T, err error) nylonpay.SdkErrorReason {
	t.Helper()
	var sdkErr *nylonpay.SDKError
	if !errors.As(err, &sdkErr) {
		t.Fatalf("expected *nylonpay.SDKError, got %T: %v", err, err)
	}
	return sdkErr.Reason
}

func TestNewMetricsClient_AsksForTheSameKeyPairAsNewClient(t *testing.T) {
	cases := map[string]nylonpay.MetricsConfig{
		"apiKey is required":               {APISecret: metricsSecret},
		`apiKey must start with "npk_"`:    {APIKey: "bad", APISecret: metricsSecret},
		"apiSecret is required":            {APIKey: metricsKey},
		`apiSecret must start with "nps_"`: {APIKey: metricsKey, APISecret: "bad"},
	}
	for message, cfg := range cases {
		t.Run(message, func(t *testing.T) {
			client, err := nylonpay.NewMetricsClient(cfg)
			if client != nil {
				t.Error("no client may be constructed from invalid credentials")
			}
			assertSDKError(t, err, nylonpay.CategoryValidation)
			var sdkErr *nylonpay.SDKError
			if errors.As(err, &sdkErr) && sdkErr.Message != message {
				t.Errorf("message = %q, want %q", sdkErr.Message, message)
			}
		})
	}
}

func TestNewMetricsClient_ReturnsANewClientOnEveryCall(t *testing.T) {
	first := metricsClient(t, nylonpay.MetricsConfig{})
	second := metricsClient(t, nylonpay.MetricsConfig{})
	if first == second {
		t.Error("each call must return a new metrics client")
	}
}

func TestMetricsClient_CarriesGetMetricsAlone(t *testing.T) {
	metrics := reflect.TypeFor[*nylonpay.MetricsClient]()
	if metrics.NumMethod() != 1 || metrics.Method(0).Name != "GetMetrics" {
		t.Errorf("the metrics client must carry GetMetrics alone, got %d methods", metrics.NumMethod())
	}
	if _, found := reflect.TypeFor[*nylonpay.NylonPayClient]().MethodByName("GetMetrics"); found {
		t.Error("the payment client must not carry GetMetrics")
	}
}

func TestGetMetrics_SendsASignedRequestThatNamesNothingButTheAction(t *testing.T) {
	server, sent := metricsServer(t, answerWithMetrics(t))
	if _, err := metricsClient(t, nylonpay.MetricsConfig{BaseURL: server.URL}).GetMetrics(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 {
		t.Fatalf("sent %d requests, want 1", len(sent))
	}

	request := <-sent
	var envelope map[string]any
	if err := json.Unmarshal(request.body, &envelope); err != nil {
		t.Fatal(err)
	}
	payload, _ := envelope["payload"].(map[string]any)
	fingerprint, _ := payload["_fingerprint"].(string)
	want := map[string]any{
		"intent":  "execute",
		"service": "sdk",
		"action":  "sdk-get-metrics",
		"payload": map[string]any{"_fingerprint": fingerprint},
	}
	if !reflect.DeepEqual(envelope, want) {
		t.Errorf("sent %v, want %v", envelope, want)
	}

	if got := request.header.Get("X-Nylon-Key"); got != metricsKey {
		t.Errorf("key header = %q, want %q", got, metricsKey)
	}
	signature, err := crypto.CreateSignature(crypto.SignatureInput{
		Fingerprint: fingerprint,
		Nonce:       request.header.Get("X-Nylon-Nonce"),
		Timestamp:   request.header.Get("X-Nylon-Timestamp"),
		Payload:     payload,
		Secret:      metricsSecret,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := request.header.Get("X-Nylon-Signature"); got != signature {
		t.Errorf("signature = %q, want %q", got, signature)
	}
}

func TestGetMetrics_ReturnsTheNumbersExactlyAsTheServerSentThem(t *testing.T) {
	server, _ := metricsServer(t, answerWithMetrics(t))
	got, err := metricsClient(t, nylonpay.MetricsConfig{BaseURL: server.URL}).GetMetrics(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	want := &nylonpay.MerchantMetrics{
		ReadAt: "2026-12-27T09:30:00.000Z",
		Wallets: []nylonpay.WalletMetrics{
			{
				Country:      "UG",
				Currency:     nylonpay.UGX,
				Balance:      "1250000.0001",
				NetCollected: "5400000",
				NetPaidOut:   "3100000",
				NetWithdrawn: "1050000",
				FeesPaid:     "162000.5",
				AverageProcessingTimeMs: nylonpay.AverageProcessingTime{
					All:        pointerTo(int64(14200)),
					Successful: pointerTo(int64(12100)),
					Failed:     pointerTo(int64(41000)),
				},
				MonthlyLimit: &nylonpay.MonthlyLimit{
					Limit: "10000000", Used: "4200000", ResetsAt: "2026-12-31T21:00:00.000Z",
				},
				Accounts: []nylonpay.AccountBalance{
					{
						ID:   "7c9e6679-7425-40de-944b-e07fc1f90ae7",
						Name: "Main", Status: "active", Currency: nylonpay.UGX, Balance: "1250000",
					},
					{
						ID:   "16fd2706-8baf-433b-82eb-8c7fada847da",
						Name: "Shop", Status: "resting", Currency: nylonpay.UGX, Balance: "0.0001",
					},
				},
			},
			{
				Country:      "UG",
				Currency:     nylonpay.USD,
				Balance:      "18.75",
				NetCollected: "18.75",
				NetPaidOut:   "0",
				NetWithdrawn: "0",
				FeesPaid:     "0.6",
				Accounts:     []nylonpay.AccountBalance{},
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestGetMetrics_SendsOneRequestWhateverGoesWrong(t *testing.T) {
	cases := map[string]struct {
		handler http.HandlerFunc
		reason  nylonpay.SdkErrorReason
	}{
		"after a 5xx": {
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"status":false,"message":"Something went wrong"}`)
			},
			reason: nylonpay.ReasonInternal,
		},
		"after a dropped connection": {
			handler: func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
			reason:  nylonpay.ReasonServicesDown,
		},
		"after a timeout": {
			handler: func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
			reason:  nylonpay.ReasonTimeout,
		},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			server, sent := metricsServer(t, test.handler)
			metrics, err := metricsClient(t, nylonpay.MetricsConfig{
				BaseURL: server.URL,
				Timeout: 200 * time.Millisecond,
			}).GetMetrics(t.Context())
			if metrics != nil {
				t.Error("a failed read must return no numbers")
			}
			if got := reasonOf(t, err); got != test.reason {
				t.Errorf("reason = %s, want %s", got, test.reason)
			}
			if len(sent) != 1 {
				t.Errorf("sent %d requests, want 1", len(sent))
			}
		})
	}
}

func TestGetMetrics_HandsARateLimitAnswerToOnErrorOnceAndReturnsIt(t *testing.T) {
	const message = "Metrics can be read once every 5 minutes. Try again in about 3 minutes."
	server, sent := metricsServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"status":false,"message":"`+message+` -- error-type: rate_limit","data":{}}`)
	})

	var reported []*nylonpay.SDKError
	_, err := metricsClient(t, nylonpay.MetricsConfig{
		BaseURL: server.URL,
		OnError: func(err *nylonpay.SDKError) { reported = append(reported, err) },
	}).GetMetrics(t.Context())

	if got := reasonOf(t, err); got != nylonpay.ReasonRateLimit {
		t.Errorf("reason = %s, want RATE_LIMIT", got)
	}
	if len(reported) != 1 || reported[0].Reason != nylonpay.ReasonRateLimit || reported[0].Message != message {
		t.Errorf("OnError got %+v, want the RATE_LIMIT answer once", reported)
	}
	if len(sent) != 1 {
		t.Errorf("sent %d requests, want 1", len(sent))
	}
}
