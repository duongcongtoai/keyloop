package grpc

import (
	"context"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"strings"
)

// MessageSizesInterceptor creates an interceptor that measures the size of incoming and outgoing gRPC messages.
// This interceptor should be set up in the gRPC server to enable the metrics.
//
// Example usage:
//
//	 s := grpc.NewServer(
//	    grpc.UnaryInterceptor(grpc.MessageSizesInterceptor()),
//	)
func MessageSizesInterceptor() grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req interface{},
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (interface{}, error) {

		service, methodName := splitMethodName(info.FullMethod)

		if typedMsg, ok := req.(proto.Message); ok {
			incomingSize := float64(proto.Size(typedMsg))
			IncomingMessageSize.WithLabelValues("unary", service, methodName).Observe(incomingSize)
		}

		resp, err := handler(ctx, req)

		if err == nil {
			if typedMsg, ok := resp.(proto.Message); ok {
				outgoingSize := float64(proto.Size(typedMsg))
				OutgoingMessageSize.WithLabelValues("unary", service, methodName).Observe(outgoingSize)
			}
		}

		return resp, err
	}
}

func splitMethodName(fullMethodName string) (string, string) {
	parts := strings.SplitN(strings.TrimPrefix(fullMethodName, "/"), "/", -1)
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return "unknown", "unknown"
}
