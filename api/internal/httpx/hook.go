package httpx

import (
	"net/http"
	"regexp"
	"strings"
)

// HookPath is where chart scripts post alerts: what follows is a user's secret
// token, which starts with HookTokenPrefix (package scriptalerts).
const (
	HookPath        = "/api/hooks/alerts/"
	HookTokenPrefix = "fth_"
)

var hookToken = regexp.MustCompile(HookTokenPrefix + `[\w-]+`)

// logPath is r's path as the logs may show it: with no alert token, also when
// the address was pasted with a mistake in it.
func logPath(r *http.Request) string {
	path := r.URL.Path
	if i := strings.Index(path, HookPath); i >= 0 {
		path = path[:i+len(HookPath)] + "[token]"
	}
	return hookToken.ReplaceAllString(path, "[token]")
}
