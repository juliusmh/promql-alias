# promql-alias

Experimental middleware/proxy for prometheus that translates label and metric names on the fly. This only implements
query, query_range and write endpoints as a proof of concept.

The use-case demonstrated here is storing UTF-8 metric/label names in a non-compatible backend, e.g. Mimir. Only metric
name is implemented currently.

- When writing a metric name with incompatible legacy label, e.g. `test.metric`, we rename the series to something else
  and _learn_ a new mapping for it.
- When parsing a query, we apply this mapping to fetch the correct data.
- When returning data, we use the reverse mapping to rename metric names to the original name.

![img.png](img.png)

```shell
$ cd proxy/
$ PROXY_ADDR=localhost:9090 go test -test.run=TestProxyServe -v
proxy_test.go:182: prometheus listening on: http://localhost:55020
New mapping "test.metric" -> "series_1754259593"
Applied mapping "test.metric" -> "series_1754259593"
Applied reverse mapping "series_1754259593" -> "test.metric"
```