// stream.go — 流式增量回调（v9.12.5）：ctx 携带回调，适配器每收到 delta 就推一次。
package llm

import "context"

type StreamFn func(delta string)

type streamKey struct{}

// WithStream 在 ctx 上挂增量回调；不改变任何函数签名。
func WithStream(ctx context.Context, fn StreamFn) context.Context {
	if fn == nil { return ctx }
	return context.WithValue(ctx, streamKey{}, fn)
}

// emitStream 取回调并推送（无回调时静默）。
func emitStream(ctx context.Context, delta string) {
	if delta == "" { return }
	if fn, ok := ctx.Value(streamKey{}).(StreamFn); ok && fn != nil { fn(delta) }
}
