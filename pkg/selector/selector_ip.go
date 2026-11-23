package selector

import (
	"net/http"

	"github.com/cyd01/gorp/pkg/backend"
	"github.com/cyd01/gorp/pkg/clientip"
)

func NewIPSelector(backends []*backend.Backend) *AffinitySelector {
	return &AffinitySelector{
		backends: backends,
		key: func(req *http.Request) string {
			return clientip.FromRequest(req)
		}}
}
