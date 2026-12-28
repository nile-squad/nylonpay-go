package nylonpay

import (
	"strings"

	"github.com/nile-squad/nylonpay-go/types"
)

// checkCredentials is the check every client runs on its key pair before it
// sends anything.
//
// A payment key and a metrics key look alike, so one set of checks keeps the
// two clients from disagreeing about what a well-formed key is. The server
// decides what a key may do.
func checkCredentials(apiKey, apiSecret string) error {
	if apiKey == "" {
		return types.NewSDKError(types.ReasonValidation, "apiKey is required", false)
	}
	if !strings.HasPrefix(apiKey, "npk_") {
		return types.NewSDKError(types.ReasonValidation, `apiKey must start with "npk_"`, false)
	}
	if apiSecret == "" {
		return types.NewSDKError(types.ReasonValidation, "apiSecret is required", false)
	}
	if !strings.HasPrefix(apiSecret, "nps_") {
		return types.NewSDKError(types.ReasonValidation, `apiSecret must start with "nps_"`, false)
	}
	return nil
}
