package proxy

import (
	"io"
	"net/http"
	"net/url"
	"path"
)

type MiddlewareFunc func(http.Handler) http.Handler

func NewProxy(upstreamURL *url.URL, middlewares ...MiddlewareFunc) (http.Handler, error) {
	client := http.DefaultClient
	next := forward(client, upstreamURL)
	for i := len(middlewares) - 1; i >= 0; i-- {
		next = middlewares[i](next)
	}
	return next, nil
}

func forward(client *http.Client, upstreamURL *url.URL) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp, err := client.Do(newForwardedRequest(r, upstreamURL))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer resp.Body.Close()

		// Copy headers first
		for k, vv := range resp.Header {
			for _, v := range vv {
				w.Header().Add(k, v)
			}
		}

		// Then write status
		w.WriteHeader(resp.StatusCode)

		// Finally, copy body
		if _, err := io.Copy(w, resp.Body); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	})
}

func newForwardedRequest(r *http.Request, upstreamURL *url.URL) *http.Request {
	newReq := r.Clone(r.Context())
	newReq.URL.Host = upstreamURL.Host
	newReq.URL.Scheme = upstreamURL.Scheme
	newReq.URL.Path = path.Join(upstreamURL.Path, r.URL.Path)
	newReq.RequestURI = ""
	return newReq
}
