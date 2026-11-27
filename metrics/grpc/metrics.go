package grpc

import (
	"github.com/prometheus/client_golang/prometheus"
)

var (
	// IncomingMessageSize is a Prometheus histogram vector that tracks the size of incoming gRPC messages in bytes.
	// The histogram uses exponential buckets starting at 32 bytes, doubling each bucket size, up to 512KB.
	// The labels are "grpc_type", "grpc_service", and "grpc_method".
	IncomingMessageSize = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "grpc_server_incoming_message_size_bytes",
			Help:    "Size of incoming gRPC messages in bytes.",
			Buckets: prometheus.ExponentialBuckets(32, 2, 14), // Start at 32 B, double each bucket size, up to 512KB
		}, []string{"grpc_type", "grpc_service", "grpc_method"},
	)

	// OutgoingMessageSize is a Prometheus histogram vector that tracks the size of outgoing gRPC messages in bytes.
	// The histogram uses exponential buckets starting at 32 bytes, doubling each bucket size, up to 512KB.
	// The labels are "grpc_type", "grpc_service", and "grpc_method".
	OutgoingMessageSize = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "grpc_server_outgoing_message_size_bytes",
			Help:    "Size of outgoing gRPC messages in bytes",
			Buckets: prometheus.ExponentialBuckets(32, 2, 14),
		},
		[]string{"grpc_type", "grpc_service", "grpc_method"},
	)
)

func init() {
	prometheus.MustRegister(IncomingMessageSize, OutgoingMessageSize)
}
