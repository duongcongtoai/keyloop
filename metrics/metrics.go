package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
)

// MustRegisterCounter creates and registers a counter.
func MustRegisterCounter(name NameOpts, help string) prometheus.Counter {
	m := prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: name.namespace,
		Subsystem: name.component,
		Name:      name.name,
		Help:      help,
	})
	prometheus.MustRegister(m)
	return m
}

// MustRegisterCounterVec creates and registers a counter vector.
func MustRegisterCounterVec(name NameOpts, help string, labelNames ...string) *prometheus.CounterVec {
	m := prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: name.namespace,
		Subsystem: name.component,
		Name:      name.name,
		Help:      help,
	}, labelNames)
	prometheus.MustRegister(m)
	return m
}

// MustRegisterGauge creates and registers a gauge.
func MustRegisterGauge(name NameOpts, help string) prometheus.Gauge {
	m := prometheus.NewGauge(prometheus.GaugeOpts{
		Namespace: name.namespace,
		Subsystem: name.component,
		Name:      name.name,
		Help:      help,
	})
	prometheus.MustRegister(m)
	return m
}

// MustRegisterGaugeVec creates and registers a gauge vector.
func MustRegisterGaugeVec(name NameOpts, help string, labelNames ...string) *prometheus.GaugeVec {
	m := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: name.namespace,
		Subsystem: name.component,
		Name:      name.name,
		Help:      help,
	}, labelNames)
	prometheus.MustRegister(m)
	return m
}

// MustRegisterHistogram creates and registers a histogram.
func MustRegisterHistogram(name NameOpts, help string) prometheus.Histogram {
	m := prometheus.NewHistogram(prometheus.HistogramOpts{
		Namespace: name.namespace,
		Subsystem: name.component,
		Name:      name.name,
		Help:      help,
	})
	prometheus.MustRegister(m)
	return m
}

// MustRegisterHistogramVec creates and registers a histogram vector.
func MustRegisterHistogramVec(name NameOpts, help string, labelNames ...string) *prometheus.HistogramVec {
	m := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: name.namespace,
		Subsystem: name.component,
		Name:      name.name,
		Help:      help,
	}, labelNames)
	prometheus.MustRegister(m)
	return m
}
