package middleware

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"

	"github.com/gogo/protobuf/proto"
	"github.com/golang/snappy"
	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/prompb"
	"github.com/prometheus/prometheus/promql/parser"

	"github.com/juliusmh/promql-alias/proxy"
)

type LabelMapping interface {
	Apply(model.LabelName, model.LabelValue) (model.LabelName, model.LabelValue, error)
	Reverse(model.LabelName, model.LabelValue) (model.LabelName, model.LabelValue, error)
}

func Alias(mapping LabelMapping) proxy.MiddlewareFunc {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			// TODO: label names, label values, series, etc...
			case "/api/v1/label/__name__/values":
				r.Header.Set("Accept-Encoding", "identity")
				rec := httptest.NewRecorder()
				next.ServeHTTP(rec, r)
				if rec.Code != http.StatusOK {
					w.WriteHeader(rec.Code)
					return
				}

				// Apply reverse mapping to response.
				var resp Response[[]string]
				if err := json.Unmarshal(bytes.TrimSpace(rec.Body.Bytes()), &resp); err != nil {
					fmt.Println(rec.Body.String())
					panic(err)
				}

				for i, value := range resp.Data {
					_, newValue, err := mapping.Reverse("__name__", model.LabelValue(value))
					if err != nil {
						panic(err)
					}
					resp.Data[i] = string(newValue)
				}
				_ = json.NewEncoder(w).Encode(resp)
			case "/api/v1/write":
				compressed, err := io.ReadAll(r.Body)
				if err != nil {
					http.Error(w, "failed to read body", http.StatusBadRequest)
					return
				}
				buf, err := snappy.Decode(nil, compressed)
				if err != nil {
					http.Error(w, "invalid snappy body", http.StatusBadRequest)
					return
				}
				req := new(prompb.WriteRequest)
				if err := proto.Unmarshal(buf, req); err != nil {
					http.Error(w, "invalid protobuf", http.StatusBadRequest)
					return
				}
				// TODO: metadata
				for i, ts := range req.Timeseries {
					for j, l := range ts.Labels {
						newName, newValue, err := mapping.Apply(
							model.LabelName(l.Name),
							model.LabelValue(l.Value),
						)
						if err != nil {
							panic(err)
						}
						ts.Labels[j].Name = string(newName)
						ts.Labels[j].Value = string(newValue)
					}
					req.Timeseries[i] = ts
				}
				data, err := proto.Marshal(req)
				if err != nil {
					http.Error(w, "failed to encode", http.StatusInternalServerError)
					return
				}
				compressed = snappy.Encode(nil, data)
				r.Body = io.NopCloser(bytes.NewReader(compressed))
				r.ContentLength = int64(len(compressed))
				next.ServeHTTP(w, r)
			case "/api/v1/query", "/api/v1/query_range":
				// Apply forward mapping to query:
				query := r.URL.Query().Get("query")
				expr, err := parser.ParseExpr(query)
				if err != nil {
					panic(err)
				}
				parser.Inspect(expr, func(node parser.Node, nodes []parser.Node) error {
					switch n := node.(type) {
					case *parser.VectorSelector:
						for i, m := range n.LabelMatchers {
							newName, newValue, err := mapping.Apply(
								model.LabelName(m.Name),
								model.LabelValue(m.Value),
							)
							if err != nil {
								panic(err)
							}
							m.Name = string(newName)
							m.Value = string(newValue)
							n.LabelMatchers[i] = m
						}
					}
					return nil
				})

				// Set query params.
				q := r.URL.Query()
				q.Set("query", expr.String())
				r.URL.RawQuery = q.Encode()

				// Forward query.
				r.Header.Set("Accept-Encoding", "identity")

				rec := httptest.NewRecorder()
				next.ServeHTTP(rec, r)
				if rec.Code != http.StatusOK {
					w.WriteHeader(rec.Code)
					return
				}

				// Apply reverse mapping to response.
				var resp Response[*QueryData]
				if err := json.Unmarshal(bytes.TrimSpace(rec.Body.Bytes()), &resp); err != nil {
					fmt.Println(rec.Body.String())
					panic(err)
				}
				switch v := resp.Data.v.(type) {
				case *model.Scalar:
				case model.Vector:
					for i := range v {
						for labelName, labelValue := range v[i].Metric {
							delete(v[i].Metric, labelName)
							newName, newValue, err := mapping.Reverse(labelName, labelValue)
							if err != nil {
								panic(err)
							}
							v[i].Metric[newName] = newValue
						}
					}
				case model.Matrix:
					for i := range v {
						for labelName, labelValue := range v[i].Metric {
							delete(v[i].Metric, labelName)
							newName, newValue, err := mapping.Reverse(labelName, labelValue)
							if err != nil {
								panic(err)
							}
							v[i].Metric[newName] = newValue
						}
					}
				default:
					panic(fmt.Sprintf("unexpected type %T", v))
				}

				// Marshal the response.
				data, err := json.Marshal(resp)
				if err != nil {
					panic(err)
				}
				w.WriteHeader(rec.Code)
				_, _ = w.Write(bytes.TrimSpace(data))
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}
