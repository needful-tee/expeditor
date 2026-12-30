package logger

import (
	"context"
	"log/slog"
	"testing"
)

func TestFromContext(t *testing.T) {
	t.Parallel()

	type otherKey struct{}

	l1 := slog.New(slog.DiscardHandler)
	l2 := slog.New(slog.DiscardHandler)
	var nilCtx context.Context

	tests := []struct {
		name string
		ctx  context.Context //nolint:containedctx // Test input.
		want *slog.Logger
	}{
		{
			name: "attached",
			ctx:  WithContext(t.Context(), l1),
			want: l1,
		},
		{
			name: "attached_to_parent",
			ctx:  context.WithValue(WithContext(t.Context(), l1), otherKey{}, 1),
			want: l1,
		},
		{
			name: "attached_again",
			ctx:  WithContext(WithContext(t.Context(), l1), l2),
			want: l2,
		},
		{
			name: "not_attached",
			ctx:  t.Context(),
			want: slog.Default(),
		},
		{
			name: "nil_logger_attached",
			ctx:  WithContext(t.Context(), nil),
			want: slog.Default(),
		},
		{
			name: "nil_context",
			ctx:  nilCtx,
			want: slog.Default(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := FromContext(tt.ctx); got != tt.want {
				t.Errorf("FromContext() = %p, want %p", got, tt.want)
			}
		})
	}
}
