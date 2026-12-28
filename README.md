# nylonpay-go

Official Go SDK for the [Nylon Pay](https://nylonpay.com) payment platform.

Collect payments, make payouts, verify phone numbers, create hosted invoices,
look up transactions, and verify webhooks. Request signing, response
verification, retries, reachability checks, and status polling are handled
inside the SDK.

This package implements the Nylon Pay SDK specification (v2.10.0) and ships its
canonical signing conformance vectors (V1-V7), security suite (S1-S22), and
integration suite (I1-I22).

## Installation

```bash
go get github.com/nile-squad/nylonpay-go@v0.3.0
```

Requires Go 1.25 or later. The SDK itself has no third-party runtime
dependencies; the integration tests load their `.env` with godotenv, which is
why `go.mod` lists it.

## Quick start

```go
client, err := nylonpay.NewClient(nylonpay.Config{
    APIKey:    os.Getenv("NYLONPAY_API_KEY"),    // npk_...
    APISecret: os.Getenv("NYLONPAY_API_SECRET"), // nps_...
    OnError: func(err *nylonpay.SDKError) {
        if err.Reason == nylonpay.ReasonServicesDown {
            log.Printf("Nylon Pay unavailable: %s", err.Message)
        }
    },
})
if err != nil {
    log.Fatal(err)
}

tx, err := client.CollectPaymentAndResolve(ctx, nylonpay.CollectPaymentInput{
    Amount:      10000, // smallest currency unit; minimum 500 UGX
    Currency:    nylonpay.UGX,
    Description: "Order #123",
    Customer: nylonpay.Customer{
        Name:        "Jane Doe",
        PhoneNumber: "0771234567",
    },
})
```

Test or live mode follows from the API key. There is no environment setting.

Construction validates credentials eagerly and caches one client per
key + secret + base URL, so calling `NewClient` again with the same credentials
hands back the same client. Pass `Force: true` for a fresh one.

## Operations

| Operation | Shape | Returns |
|---|---|---|
| `CollectPayment` | async | `*PaymentInstance` |
| `CollectPaymentAndResolve` | blocking | `*Transaction` |
| `MakePayout` | async | `*PaymentInstance` |
| `MakePayoutAndResolve` | blocking | `*Transaction` |
| `GetStatus` | sync | `*StatusResponse` |
| `GetTransaction` | sync | `*Transaction` |
| `ListTransactions` | sync | `*ListTransactionsResponse` |
| `GetTransactionsByTag` | sync | `*ListTransactionsResponse` |
| `VerifyPhone` | sync | `*PhoneVerification` |
| `CreateInvoice` | sync | `*InvoiceResponse` |
| `VerifyWebhookSignature` | utility | `bool` |

### CollectPayment

The async form. It returns as soon as the collection is initiated, with an
instance that polls in the background.

```go
method := nylonpay.PaymentMethodMobileMoney

instance, err := client.CollectPayment(ctx, nylonpay.CollectPaymentInput{
    Amount:      10000,
    Currency:    nylonpay.UGX,
    Description: "Order #1234",
    Customer: nylonpay.Customer{
        Name:        "Jane Doe",
        PhoneNumber: "0771234567",
    },
    Method: &method,
    Sms:    &nylonpay.CollectSms{Message: "Thanks. Your balance is UGX 40,000."},
})
if err != nil {
    return err // your input was invalid
}
defer instance.Close()
```

`Reference` is optional and must be a UUID when supplied; omit it and one is
generated. `Sms` is optional (1 to 160 UTF-16 characters after trimming, sent
on success for 50 UGX from your main UGX wallet; skipped if short; sandbox
payments never send).

### CollectPaymentAndResolve

The blocking form. One request and one response, continuing client-side polling
if the server's inline poll budget expires while still pending.

```go
tx, err := client.CollectPaymentAndResolve(ctx, nylonpay.CollectPaymentInput{
    Amount:      5000,
    Currency:    nylonpay.UGX,
    Description: "Quick payment",
    Customer: nylonpay.Customer{
        Name:        "Jane Doe",
        PhoneNumber: "0771234567",
    },
})
if err != nil {
    return err
}

log.Printf("paid: %s (%s)", tx.Reference, tx.Status)
```

### Sandbox testing (`TestOutcome` and `Prompt`)

With a sandbox key (`npk_test_...`):

- Set `TestOutcome` to `SandboxTestOutcomeSuccess`, `SandboxTestOutcomeFail`,
  or any `FailureCode` literal (including `FailureCodePinInvalid` and
  `FailureCodePromptExpired`) to force that result deterministically.
- Set `Prompt` to `SandboxPromptPin` (`"pin"`) to hold the payment until you
  enter the customer's 5-digit PIN on the dashboard Sandbox phone simulator (up
  to about 2 minutes, 3 tries). When both are set, `TestOutcome` wins.
- Passing either option with a live key fails with `ReasonValidation`.

### MakePayout

Disburse funds to a destination mobile-money wallet or bank account.
`Destination.Phone` is required on every payout.

```go
instance, err := client.MakePayout(ctx, nylonpay.MakePayoutInput{
    Amount:      50000, // minimum 5000 UGX; no Nylon floor for other currencies
    Currency:    nylonpay.UGX,
    Description: "Refund for order #1234",
    Customer: nylonpay.Customer{
        Name:        "Jane Doe",
        PhoneNumber: "0771234567",
    },
    Destination: nylonpay.Destination{
        AccountHolderName: "Jane Doe",
        AccountNumber:     "0771234567",
        Phone:             "0771234567",
    },
})
if err != nil {
    return err
}
defer instance.Close()

tx, err := instance.Wait(ctx)
```

### MakePayoutAndResolve

The blocking payout.

```go
tx, err := client.MakePayoutAndResolve(ctx, nylonpay.MakePayoutInput{
    Amount:      50000,
    Currency:    nylonpay.UGX,
    Description: "Refund",
    Customer: nylonpay.Customer{
        Name:        "Jane Doe",
        PhoneNumber: "0771234567",
    },
    Destination: nylonpay.Destination{
        AccountHolderName: "Jane Doe",
        AccountNumber:     "0771234567",
        Phone:             "0771234567",
    },
})
```

### Payout lifecycle

`MakePayout` returns immediately with a reference for tracking and idempotent
retries. The status moves through:

- `TransactionStatusPending`: accepted and queued
- `TransactionStatusProcessing`: in flight
- `TransactionStatusOnHold`: waiting on review; non-terminal, completes on its own
- `TransactionStatusSuccessful`: funds sent to the destination
- `TransactionStatusFailed`: failed; funds refunded to your account
- `TransactionStatusCancelled`: cancelled

Polling continues through `on_hold`. `StatusText` carries a plain-language
review message when available.

### GetStatus, GetTransaction, VerifyPhone, CreateInvoice

- `GetStatus(ctx, GetStatusInput{Reference})` performs a one-shot status check
  returning `ID`, `Reference`, `Status`, `Amount`, `Currency`, `OperatorTid`,
  `FailureReason`, `FailureCategory`, `FailureCode`, `StatusText`, `Delayed`,
  and `UpdatedAt`.
- `GetTransaction(ctx, GetTransactionInput{ID, Reference})` returns the full
  `Transaction` record (at least one of `ID` or `Reference` is required).
- `VerifyPhone(ctx, VerifyPhoneInput{PhoneNumber, Purpose})` pre-validates a
  number and returns the registered name.
- `CreateInvoice(ctx, CreateInvoiceInput{...})` creates a hosted invoice and
  emails `PaymentLink` to the customer. Invoices require Level 2 verification
  and live-mode keys.

### Tracking a payment with events

```go
instance, err := client.CollectPayment(ctx, input)
if err != nil {
    return err // your input was invalid
}
defer instance.Close()

instance.
    On(nylonpay.PaymentEventProcessing, func(e nylonpay.EventData) {
        log.Printf("in flight: %s", e.Reference)
    }).
    On(nylonpay.PaymentEventSuccess, func(e nylonpay.EventData) {
        fulfill(e.Transaction)
    }).
    On(nylonpay.PaymentEventError, func(e nylonpay.EventData) {
        log.Printf("error: %v (%s)", e.Err, e.Reason)
    })

tx, err := instance.Wait(ctx)
```

Events are `processing`, `success`, `failed`, `cancelled`, and `error`. Each
fires at most once. Call `Close()` on any instance you abandon without waiting.

### Webhooks

```go
body, _ := io.ReadAll(r.Body)

if !nylonpay.VerifyWebhookSignature(nylonpay.VerifyWebhookInput{
    Payload:   body, // the exact bytes received
    Signature: r.Header.Get("x-nylon-signature"),
    Secret:    webhookSecret,
}) {
    http.Error(w, "invalid signature", http.StatusUnauthorized)
    return
}

var delivery nylonpay.WebhookPayload
json.Unmarshal(body, &delivery)
```

Pass the **raw bytes** and your **webhook secret** (separate from `APISecret`).
`ToleranceSeconds` defaults to `300`. `0` means zero seconds (maximum
strictness), not disabled; opt out with `nylonpay.DisableFreshnessCheck`.

## Metrics

Read your balances and totals from your own system: the same figures as the
balance card on your dashboard. Metrics have their own client and their own kind
of key. Create the key under **API Settings** on your dashboard, with the type
**Metrics (read only)**. Owners and admins can create one, and it is a live key.

```go
metrics, err := nylonpay.NewMetricsClient(nylonpay.MetricsConfig{
    APIKey:    os.Getenv("NYLONPAY_METRICS_KEY"),
    APISecret: os.Getenv("NYLONPAY_METRICS_SECRET"),
})
if err != nil {
    return err
}

result, err := metrics.GetMetrics(ctx)
if err != nil {
    return err
}
for _, wallet := range result.Wallets {
    log.Printf("%s %s", wallet.Currency, wallet.Balance)
}
```

**Read once every 5 minutes.** The limit is shared by every metrics key of your
business. A request inside that time fails with `ReasonRateLimit`, and the
message says how long to wait. Save the answer and show it from your own system
in between.

Each wallet carries:

| Field | Description |
|---|---|
| `Country`, `Currency` | Which wallet this is |
| `Balance` | The balance your dashboard shows for the wallet |
| `NetCollected` | What came in, less the fees you paid on it |
| `NetPaidOut` | What went out in payouts, with their fees |
| `NetWithdrawn` | What you withdrew, with its fees |
| `FeesPaid` | Every Nylon Pay fee on the wallet |
| `AverageProcessingTimeMs` | `All`, `Successful` and `Failed`, in milliseconds. `nil` while no payment has finished that way |
| `MonthlyLimit` | `Limit`, `Used`, `Reached` and `ResetsAt`. `nil` on a wallet with no monthly limit |
| `Accounts` | The accounts under the wallet: `ID`, `Name`, `Status`, `Currency`, `Balance` |

Amounts are decimal strings in the wallet's own currency, for example
`"1250000"` or `"18.75"`; `new(big.Rat).SetString(wallet.Balance)` reads one
exactly. The totals cover the life of the wallet. `ReadAt` on the answer is when
the figures were read.

`MetricsConfig` takes `APIKey`, `APISecret`, `BaseURL`, `Timeout`, `HTTPClient`
and `OnError`, with the same defaults as `Config`. `GetMetrics` sends one request
and reports the outcome.

## Error handling

Every error is an `*SDKError` with an ALL-CAPS `Reason`. Branch on `Reason`,
never on message text or HTTP status:

```go
var sdkErr *nylonpay.SDKError
if errors.As(err, &sdkErr) {
    switch sdkErr.Reason {
    case nylonpay.ReasonDuplicate:
        // reference belongs to another account; use a new UUID
    case nylonpay.ReasonRateLimit:
        // back off before retrying
    case nylonpay.ReasonNetwork:
        // host has no internet connection
    case nylonpay.ReasonServicesDown:
        // Nylon Pay did not complete the request
    }
}
```

Reasons: `AUTH`, `VALIDATION`, `LIMIT`, `RATE_LIMIT`, `ACCOUNT`, `PROVIDER`,
`DUPLICATE`, `NOT_FOUND`, `INTERNAL`, `NETWORK`, `SERVICES_DOWN`, `TIMEOUT`.
`Category` remains as a deprecated alias derived from `Reason`.

## Supported currencies

Live payment currencies: `UGX`, `KES`, `TZS`, `RWF`, `CDF`, and `XAF` (also
accepts `USD`, `EUR`, `GBP` in the `Currency` enum). Amounts are always `int64`
integers in the smallest unit. Local phone numbers are normalized using the
payment currency's dial code (UGX `256`, KES `254`, TZS `255`, RWF `250`, CDF
`243`, XAF `242` keeping its leading `0`).

## Configuration

| Field | Default | Notes |
|---|---|---|
| `APIKey` | required | must start with `npk_` |
| `APISecret` | required | must start with `nps_` |
| `BaseURL` | `https://api.nylonpay.com/api/services` | `LegacyBaseURL` also exported |
| `Timeout` | `90s` | per HTTP attempt |
| `MaxRetries` | `3` | pass a negative value to disable |
| `MaxPollInterval` | `2s` | base poll interval (doubles up to 15s) |
| `MaxPollDuration` | none | zero polls until terminal |
| `MaxPollAttempts` | none | zero polls until terminal |
| `OnDelayed` | `wait` | or `return` |
| `HTTPClient` | `http.Client` | substitute your own |
| `MaxResponseBytes` | `10 MB` | response body cap during read |
| `Force` | `false` | bypass the client cache |
| `Hooks` | none | `BeforeCollect`, `AfterCollect`, `BeforePayout`, `AfterPayout` |
| `OnError` | none | global error callback for all operations on this client |

## Testing

```bash
make test              # unit + security suites
make test-race         # with the race detector
make test-integration  # needs sandbox credentials in .env
```

## License

See [LICENSE](./LICENSE).
