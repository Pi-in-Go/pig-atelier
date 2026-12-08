package piatelier

import "github.com/MichaelKinsy/PiG/extensions/sdk"

// isProjectExplicitlyTrusted queries PiG's three-state project trust API
// (sdk.Context.ProjectTrustState, D668) and returns true only when the host
// explicitly reports ProjectTrustStateTrusted ("trusted").
//
// ProjectTrustStateRefused, ProjectTrustStateUndecided, any unknown state, or
// any host/transport error (including older hosts that do not implement
// projectTrustState) are treated as not trusted.
func isProjectExplicitlyTrusted(ctx sdk.Context) bool {
	state, err := ctx.ProjectTrustState()
	if err != nil {
		return false
	}
	return state == sdk.ProjectTrustStateTrusted
}
