package app

import (
	"net/http"
	"time"

	"muhasabah/server/internal/platform"
)

// tooOld answers versions of the app from before entries were locked. They sent readable entries to
// these addresses. Nothing they send is read or kept: the body isn't even looked at.
//
// A change gets 503, because such an app throws an entry away on any 4xx and keeps it on 503.
func tooOld(web *platform.Web) {
	const message = "This version of Muhasabah is too old. Please update the app."
	answer := func(w http.ResponseWriter, r *http.Request) error {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			return platform.NewProblem(http.StatusGone, "APP_TOO_OLD", message)
		}
		return platform.TryAgain("APP_TOO_OLD", message, time.Hour)
	}
	for _, area := range []string{"tracking", "customization", "routine", "prayer-times", "reference", "users/profile", "users/onboarding"} {
		web.Handle("/api/v1/"+area, answer)
		web.Handle("/api/v1/"+area+"/", answer)
	}
}
