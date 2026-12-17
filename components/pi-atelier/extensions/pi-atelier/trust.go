package piatelier

import "github.com/Pi-in-Go/PiG/extensions/sdk"

// isProjectExplicitlyTrusted queries PiG's project trust API
// (sdk.Context.IsProjectTrusted) and returns true only when the host
// reports the project as trusted.
//
// False or any host/transport error (including older hosts that do not
// implement isProjectTrusted) is treated as not trusted.
func isProjectExplicitlyTrusted(ctx sdk.Context) bool {
	trusted, err := ctx.IsProjectTrusted()
	if err != nil {
		return false
	}
	return trusted
}
