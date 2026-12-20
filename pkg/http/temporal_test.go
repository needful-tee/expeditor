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
}

//nolint:unused // Required by the [client.Client] interface.
func (s stuckTemporal) CheckHealth(ctx context.Context, _ *client.CheckHealthRequest) (*client.CheckHealthResponse, error) {
	<-ctx.Done()
	s.canceled <- context.Cause(ctx)
	return nil, errors.New("health check error: context is done")
}
