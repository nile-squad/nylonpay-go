---
name: nylonpay-go
description: Use when integrating Nylon Pay into a server-side Go app, collecting payments, sending payouts, checking transaction status, verifying phone numbers, creating hosted invoices, reading balances and totals, or verifying webhook signatures via the github.com/nile-squad/nylonpay-go SDK.
---

# Nylon Pay Go SDK

Server-side SDK for Nylon Pay. Go 1.25+, zero third-party runtime dependencies.
Module path: `github.com/nile-squad/nylonpay-go`.

Integration flows (language-agnostic):
[Nylon Pay integration skill](https://docs.nylonpay.com/docs/skills).
This file covers Go setup and syntax. Method names are PascalCase.
Hub: [nylonpay-overview](https://github.com/nile-squad/nylonpay-overview).

## Setup

```bash
go get github.com/nile-squad/nylonpay-go
```

```go
import (
    "os"
    nylonpay "github.com/nile-squad/nylonpay-go"
)

client, err := nylonpay.NewClient(nylonpay.Config{
    APIKey:    os.Getenv("NYLONPAY_API_KEY"),    // must start with "npk_"
    APISecret: os.Getenv("NYLONPAY_API_SECRET"), // must start with "nps_"
    OnError: func(err *nylonpay.SDKError) {
        if err.Reason == nylonpay.ReasonServicesDown {
            pausePaymentAttempts(err.Message)
        }
    },
})
```

- Server-side only. Never ship `APISecret` to a browser or mobile client.
- Test vs live mode comes from the **key**. Use your sandbox key for test
  transactions and your live key for real money.
- With a sandbox key, pass `TestOutcome` (`SandboxTestOutcomeSuccess`,
  `SandboxTestOutcomeFail`, or any `FailureCode` literal such as
  `FailureCodePinInvalid` / `FailureCodePromptExpired`) on collections or
  payouts to force the outcome. Omit it and the sandbox decides at random.
- With a sandbox key, pass `Prompt: &pin` (`SandboxPromptPin`) to hold a test
  payment until the merchant types the customer's 5-digit PIN on the dashboard
  phone simulator (up to about 2 minutes, 3 tries). `TestOutcome` wins if both
  are set, and a live key rejects either with a `VALIDATION` error.
- Amounts are `int64` integers in the currency's smallest tracked unit (for
  example `10000`). Only `UGX` has a client-side minimum (500 to collect, 5000
  to pay out); other markets (`KES`, `TZS`, `RWF`, `CDF`, `XAF`) have no Nylon
  floor.
- Payments move in `UGX`, `KES`, `TZS`, `RWF`, `CDF` and `XAF`.

## Error handling

Every operation returns standard Go errors; recover `*nylonpay.SDKError` with
`errors.As` and branch on `Reason` (never on message text or HTTP status):

```go
status, err := client.GetStatus(ctx, nylonpay.GetStatusInput{
    Reference: "550e8400-e29b-41d4-a716-446655440000",
})
if err != nil {
    var sdkErr *nylonpay.SDKError
    if errors.As(err, &sdkErr) {
        switch sdkErr.Reason {
        case nylonpay.ReasonNetwork:
            // host has no internet connection
        case nylonpay.ReasonServicesDown:
            // Nylon Pay did not complete the request
        case nylonpay.ReasonDuplicate:
            // reference belongs to another account; retry with a new UUID
        }
    }
    return err
}
```

## Choosing an operation

| Goal | Use | Shape |
|---|---|---|
| Take money, react to live updates | `CollectPayment` | `*PaymentInstance` (events) |
| Take money, block until final state | `CollectPaymentAndResolve` | `(*Transaction, error)` |
| Send money, react to live updates | `MakePayout` | `*PaymentInstance` (`Destination.Phone` required) |
| Send money, block until final state | `MakePayoutAndResolve` | `(*Transaction, error)` (`Destination.Phone` required) |
| One-shot status | `GetStatus` | `(*StatusResponse, error)` |
| Full transaction record | `GetTransaction` | `(*Transaction, error)` (`ID` or `Reference`) |
| List or filter transactions | `ListTransactions` / `GetTransactionsByTag` | `(*ListTransactionsResponse, error)` |
| Pre-validate a phone / get name | `VerifyPhone` | `(*PhoneVerification, error)` |
| Hosted payment link (Level 2 KYC) | `CreateInvoice` | `(*InvoiceResponse, error)` with `.PaymentLink` |
| Authenticate an incoming webhook | `VerifyWebhookSignature` | `bool` |
| Read balances and totals | `GetMetrics` on the metrics client | `(*MerchantMetrics, error)` |

## Event-driven flow

```go
instance, err := client.CollectPayment(ctx, nylonpay.CollectPaymentInput{
    Amount:      10000,
    Currency:    nylonpay.UGX,
    Customer:    nylonpay.Customer{Name: "Jane", PhoneNumber: "+256700000000"},
    Description: "Order #1234",
})
if err != nil {
    return err // client-side validation error only
}
defer instance.Close()

instance.
    On(nylonpay.PaymentEventSuccess, func(e nylonpay.EventData) { fulfillOrder(e.Transaction) }).
    On(nylonpay.PaymentEventFailed, func(e nylonpay.EventData) { notifyCustomer(e.Err) })

tx, err := instance.Wait(ctx)
```

Events: `processing`, `success`, `failed`, `cancelled`, `error`. Always call
`instance.Close()` if you abandon an instance without waiting.

## Webhooks

Verify the signature on the **raw request body bytes** using your **webhook
secret** (separate from `APISecret`):

```go
body, _ := io.ReadAll(r.Body)
ok := nylonpay.VerifyWebhookSignature(nylonpay.VerifyWebhookInput{
    Payload:   body,
    Signature: r.Header.Get("x-nylon-signature"),
    Secret:    os.Getenv("NYLONPAY_WEBHOOK_SECRET"),
})
if !ok {
    http.Error(w, "Invalid signature", http.StatusUnauthorized)
    return
}
```

`ToleranceSeconds` defaults to `300`. `0` means zero seconds (maximum
strictness), not disabled; opt out deliberately with `DisableFreshnessCheck`.

## Metrics

Balances and totals come from a separate client with its own kind of key, type
**Metrics (read only)** under API Settings on the dashboard:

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
saveBalances(result.Wallets, result.ReadAt)
```

- Live only. A payment key or a sandbox key on this client fails with
  `ReasonAuth`, and so does a metrics key on `NewClient`.
- One read every 5 minutes for each business. Sooner fails with
  `ReasonRateLimit`. Read on a schedule, save the answer, and show the saved copy.
- Amounts are decimal strings such as `"18.75"`. Read them with `math/big.Rat` or
  a decimal package; `float64` can lose cents.
- An account `Status` is `"active"` or `"suspended"` today. Treat any other value
  as not active.

## Gotchas

- Use the raw, unparsed body bytes for `VerifyWebhookSignature`.
- `Sms: &nylonpay.CollectSms{Message: "..."}` on `CollectPayment` or
  `CollectPaymentAndResolve` sends your own text on success (1 to 160 UTF-16
  characters after trimming, 50 UGX from your main UGX wallet; skipped if short;
  sandbox never sends).
- Always provide `Destination.Phone` on payouts; the server requires it on every
  payout.
- Idempotency: pass a stable UUID `Reference` you own, or omit it for an
  auto-generated UUID v4.
- This SDK follows the
  [Nylon Pay SDK Spec](https://github.com/nile-squad/specs/blob/main/nylonpay-sdk-spec/spec.md).

## Other language SDKs

| Language | Package | SDK skill |
|---|---|---|
| TypeScript | [`@nile-squad/nylonpay-ts`](https://github.com/nile-squad/nylonpay-ts) | [SKILL.md](https://github.com/nile-squad/nylonpay-ts/blob/main/SKILL.md) |
| Python | [`nylonpay-py`](https://github.com/nile-squad/nylonpay-py) | [SKILL.md](https://github.com/nile-squad/nylonpay-py/blob/main/SKILL.md) |
| PHP | [`nile-squad/nylonpay-php`](https://github.com/nile-squad/nylonpay-php) | [SKILL.md](https://github.com/nile-squad/nylonpay-php/blob/main/SKILL.md) |
| Kotlin / Java | [`nile-squad/nylonpay-kt`](https://github.com/nile-squad/nylonpay-kt) | [SKILL.md](https://github.com/nile-squad/nylonpay-kt/blob/main/SKILL.md) |

Integration skill: [docs](https://docs.nylonpay.com/docs/skills).
Hub: [nylonpay-overview](https://github.com/nile-squad/nylonpay-overview).
