package http

import (
	"context"
	"errors"

	"go.temporal.io/sdk/client"
)

// fakeTemporal is a [client.Client] which is healthy unless it has an error to report.
type fakeTemporal struct {
	client.Client

	err error
}

func (f fakeTemporal) CheckHealth(context.Context, *client.CheckHealthRequest) (*client.CheckHealthResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &client.CheckHealthResponse{}, nil
}

// stuckTemporal is a [client.Client] whose health check blocks until its context is done, and then reports
// the cause to the test. Like the Temporal SDK, it returns an error that doesn't wrap the context's error.
type stuckTemporal struct {
	client.Client

	canceled chan<- error
	succeed  bool // Respond successfully in the end, instead of returning an error.
}

//nolint:unused // Required by the [client.Client] interface.
func (s stuckTemporal) CheckHealth(ctx context.Context, _ *client.CheckHealthRequest) (*client.CheckHealthResponse, error) {
	<-ctx.Done()
	s.canceled <- context.Cause(ctx)
	if s.succeed {
		return &client.CheckHealthResponse{}, nil
	}
	return nil, errors.New("health check error: context is done")
}

// deafTemporal is a [client.Client] whose health check ignores its context, and blocks until the test releases it.
type deafTemporal struct {
	client.Client

	release <-chan struct{}
}

func (d deafTemporal) CheckHealth(context.Context, *client.CheckHealthRequest) (*client.CheckHealthResponse, error) {
	<-d.release
	return nil, errors.New("released by the test")
}
