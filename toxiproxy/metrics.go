package toxiproxy

// Toxiproxy's Prometheus metrics (metrics.go, collectors/) are not ported: mock.go has
// no dependency on the Prometheus client. The container is kept so that the API matches.

// NewMetricsContainer returns an empty metrics container.
func NewMetricsContainer() *metricsContainer { return &metricsContainer{} }

type metricsContainer struct{}
