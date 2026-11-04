package store

import "context"

type computerKey struct{}

func WithComputer(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, computerKey{}, id)
}
func ComputerID(ctx context.Context) int64 {
	if id, ok := ctx.Value(computerKey{}).(int64); ok {
		return id
	}
	return 1
}
