package media

import "net/http"

var watchPage = pageTemplate("watch.html", nil)

// Watch links carry the source in the fragment. Rendering this page never
// starts a download or a stream, including for link previews and crawlers.
func WatchIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex")
	_ = watchPage.Execute(w, nil)
}
