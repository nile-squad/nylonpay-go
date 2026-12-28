package nylonpay

import (
	"context"
	"net/http"
	"time"

	"github.com/nile-squad/nylonpay-go/internal/core"
	"github.com/nile-squad/nylonpay-go/types"
)

// metricsRetries is zero because the server answers one metrics request every 5
// minutes for each business. A repeat is refused, and would hide the first
// error behind a RATE_LIMIT.
const metricsRetries = 0

// MetricsConfig configures a metrics client. Only APIKey and APISecret are
// required, and the defaults match Config.
type MetricsConfig struct {
	// APIKey is a metrics key. Every other kind of key is refused by the server.
	APIKey string
	// APISecret must start with "nps_".
	APISecret string
	// BaseURL overrides the endpoint. Defaults to the production endpoint.
	BaseURL string
	// Timeout bounds the HTTP request. Defaults to 90s.
	Timeout time.Duration
	// HTTPClient substitutes the HTTP client, for tests or custom transports.
	HTTPClient *http.Client
	// OnError receives the structured error GetMetrics returns. A panic inside
	// it is contained.
	OnError types.SDKErrorHandler
}

// MetricsClient reads balances and totals.
//
// It is a separate client because a metrics key reads and does nothing else: the
// code that holds one gets no payment operation to call. It is safe for
// concurrent use.
type MetricsClient struct {
	transport *core.Transport
}

// NewMetricsClient validates cfg and returns a new metrics client.
//
// Make the key under API Settings on your dashboard, with the type
// "Metrics (read only)". A client with missing or malformed credentials cannot
// be constructed.
func NewMetricsClient(cfg MetricsConfig) (*MetricsClient, error) {
	if err := checkCredentials(cfg.APIKey, cfg.APISecret); err != nil {
		return nil, err
	}

	return &MetricsClient{
		transport: core.NewTransport(core.TransportConfig{
			APIKey:     cfg.APIKey,
			APISecret:  cfg.APISecret,
			BaseURL:    cfg.BaseURL,
			Timeout:    cfg.Timeout,
			MaxRetries: metricsRetries,
			HTTPClient: cfg.HTTPClient,
			OnError:    cfg.OnError,
		}),
	}, nil
}

// GetMetrics reads every wallet in the business: balances, totals and accounts.
//
// Nylon Pay answers once every 5 minutes for each business. A call inside that
// time fails with ReasonRateLimit, and the message says how long to wait. Each
// call sends one request.
func (c *MetricsClient) GetMetrics(ctx context.Context) (*types.MerchantMetrics, error) {
	var metrics types.MerchantMetrics
	if err := c.transport.Send(ctx, core.TransportRequest{
		Action: core.ActionGetMetrics,
	}, &metrics); err != nil {
		return nil, err
	}
	return &metrics, nil
}
