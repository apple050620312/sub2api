package service

import (
	"context"
	"time"
)

type openAIOverloadReplaySignalKey struct{}

// WithOpenAIOverloadReplayDeadline limits an in-flight replay until it starts
// answering. The separate signal survives HTTP's detached usage-drain context.
// disarm stops the timer without canceling a response that is now streaming.
func WithOpenAIOverloadReplayDeadline(ctx context.Context, deadline time.Time) (bounded context.Context, disarm func(), release func()) {
	signal, cancel := context.WithCancelCause(context.Background())
	timer := time.AfterFunc(time.Until(deadline), func() { cancel(context.DeadlineExceeded) })
	bounded, releaseBounded := openAIOverloadReplayContext(context.WithValue(ctx, openAIOverloadReplaySignalKey{}, signal))
	disarm = func() { timer.Stop() }
	release = func() {
		disarm()
		releaseBounded()
		cancel(nil)
	}
	return bounded, disarm, release
}

// OpenAIOverloadReplayExpired distinguishes the replay timer from client cancellation.
func OpenAIOverloadReplayExpired(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	signal, _ := ctx.Value(openAIOverloadReplaySignalKey{}).(context.Context)
	return signal != nil && signal.Err() != nil
}

func openAIOverloadReplayContext(ctx context.Context) (context.Context, func()) {
	signal, ok := ctx.Value(openAIOverloadReplaySignalKey{}).(context.Context)
	if !ok {
		return ctx, nil
	}
	bounded, cancel := context.WithCancelCause(ctx)
	if signal.Err() != nil {
		cancel(context.Cause(signal))
	}
	stop := context.AfterFunc(signal, func() { cancel(context.Cause(signal)) })
	return bounded, func() {
		stop()
		cancel(nil)
	}
}
