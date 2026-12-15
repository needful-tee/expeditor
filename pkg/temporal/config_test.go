package temporal_test

import (
	"reflect"
	"testing"

	"needful-t.ee/expeditor/pkg/config"
	"needful-t.ee/expeditor/pkg/temporal"
)

func TestCheckConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cfg     config.Temporal
		want    config.Temporal
		wantErr bool
	}{
		{
			name: "default_values",
			want: config.Temporal{
				Address:   temporal.DefaultAddress,
				Namespace: temporal.DefaultNamespace,
				TaskQueue: temporal.DefaultTaskQueue,
			},
		},
		{
			name: "partial_values",
			cfg: config.Temporal{
				Namespace: "custom_ns",
			},
			want: config.Temporal{
				Address:   temporal.DefaultAddress,
				Namespace: "custom_ns",
				TaskQueue: temporal.DefaultTaskQueue,
			},
		},
		{
			name: "custom_values",
			cfg: config.Temporal{
				Address:   "localhost:5678",
				Namespace: "custom_ns",
				TaskQueue: "custom_tq",
				NoVersion: true,
			},
			want: config.Temporal{
				Address:   "localhost:5678",
				Namespace: "custom_ns",
				TaskQueue: "custom_tq",
				NoVersion: true,
			},
		},
		{
			name: "reserved_task_queue",
			cfg: config.Temporal{
				TaskQueue: "__temporal_kaboom",
			},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// The other sections must stay as they are.
			other := config.Webhook{Address: "localhost:1234"}
			got := &config.Details{Webhook: other, Temporal: tt.cfg}

			err := temporal.CheckConfig(got)
			if tt.wantErr {
				if err == nil {
					t.Error("CheckConfig() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckConfig() error = %v, want nil", err)
			}

			want := &config.Details{Webhook: other, Temporal: tt.want}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("CheckConfig() result = %+v, want %+v", got, want)
			}
		})
	}
}
