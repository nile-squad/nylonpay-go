package types

// MerchantMetrics is every wallet in the business the metrics key belongs to.
//
// Amounts are decimal strings in the wallet's own currency, because a balance
// can carry decimals that a float64 would lose. Read one exactly with
// math/big.Rat or a decimal package.
type MerchantMetrics struct {
	// ReadAt is when Nylon Pay read these numbers, in RFC 3339 form.
	ReadAt  string          `json:"readAt"`
	Wallets []WalletMetrics `json:"wallets"`
}

// WalletMetrics is one wallet: its balance, its totals and the accounts under
// it.
type WalletMetrics struct {
	// Country is the ISO 3166 two-letter code of the wallet's country.
	Country  string   `json:"country"`
	Currency Currency `json:"currency"`
	// Balance is the wallet's balance as the dashboard shows it.
	Balance string `json:"balance"`
	// NetCollected is what came in, less the fees the merchant paid on it.
	NetCollected string `json:"netCollected"`
	// NetPaidOut is what went out in payouts, with their fees.
	NetPaidOut string `json:"netPaidOut"`
	// NetWithdrawn is what was withdrawn, with its fees.
	NetWithdrawn string `json:"netWithdrawn"`
	// FeesPaid is every Nylon Pay fee on the wallet.
	FeesPaid                string                `json:"feesPaid"`
	AverageProcessingTimeMs AverageProcessingTime `json:"averageProcessingTimeMs"`
	// MonthlyLimit is nil on a wallet that carries no monthly limit.
	MonthlyLimit *MonthlyLimit    `json:"monthlyLimit"`
	Accounts     []AccountBalance `json:"accounts"`
}

// AverageProcessingTime is how long payments took to finish, in whole
// milliseconds. A part is nil while no payment has finished that way.
type AverageProcessingTime struct {
	All        *int64 `json:"all"`
	Successful *int64 `json:"successful"`
	Failed     *int64 `json:"failed"`
}

// MonthlyLimit is how much of a wallet's monthly limit is used.
type MonthlyLimit struct {
	Limit string `json:"limit"`
	// Used is what counted toward the limit so far this month.
	Used    string `json:"used"`
	Reached bool   `json:"reached"`
	// ResetsAt is when the count starts again, in RFC 3339 form.
	ResetsAt string `json:"resetsAt"`
}

// AccountBalance is one account under a wallet, with its balance.
type AccountBalance struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Status is "active" or "suspended" today. Treat any other value as not
	// active.
	Status   string   `json:"status"`
	Currency Currency `json:"currency"`
	Balance  string   `json:"balance"`
}
