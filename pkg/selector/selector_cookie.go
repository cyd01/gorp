package selector

import (
	"github.com/cyd01/gorp/pkg/backend"
	"math/rand"
	"net/http"
	"strconv"
)

func NewCookieSelector(backends []*backend.Backend, name string) *AffinitySelector {
	selector := NewAffinitySelector(backends, name, func(req *http.Request) string {
		cookie, err := req.Cookie(name)
		if err == nil && cookie.Value != "" {
			return cookie.Value
		}
		return strconv.Itoa(rand.Intn(len(backends)))
	})
	selector.backendIndex = func(req *http.Request) (int, bool) {
		cookie, err := req.Cookie(name)
		if err != nil {
			return 0, false
		}
		return parseBackendAffinityIndex(cookie.Value, len(backends))
	}
	return selector
}
