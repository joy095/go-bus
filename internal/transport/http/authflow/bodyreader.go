package authflow

import (
	"net/http"

	"github.com/aarondl/authboss/v3"
	"github.com/aarondl/authboss/v3/defaults"
)

// bodyReader reads GET requests from the query string and everything else with
// the configured (JSON) reader. Links in emails are GETs with no body, so a
// JSON-only reader can never see their token.
type bodyReader struct {
	body  authboss.BodyReader
	query authboss.BodyReader
}

func newBodyReader(body authboss.BodyReader) bodyReader {
	return bodyReader{body: body, query: defaults.NewHTTPBodyReader(false, false)}
}

func (b bodyReader) Read(page string, r *http.Request) (authboss.Validator, error) {
	if r.Method == http.MethodGet {
		return b.query.Read(page, r)
	}
	return b.body.Read(page, r)
}
