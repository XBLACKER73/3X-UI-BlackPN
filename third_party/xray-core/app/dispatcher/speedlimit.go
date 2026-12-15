package dispatcher

import (
	"context"
	"sync"
	"time"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/common/speedlimit"
)

// connectSpeedLimit resolves the effective upload/download shapers for the
// connection's user and inbound. When a limit is active, raw splice copy is
// disabled so every byte passes through the throttled link wrappers.
func connectSpeedLimit(ctx context.Context) (*speedlimit.Limiter, *speedlimit.Limiter) {
	inbound := session.InboundFromContext(ctx)
	if inbound == nil {
		return nil, nil
	}
	email := ""
	if inbound.User != nil {
		email = inbound.User.Email
	}
	up, down := speedlimit.LimitersFor(email, inbound.Tag)
	if up != nil || down != nil {
		inbound.CanSpliceCopy = 3
	}
	return up, down
}

// throttleWriter paces data written towards the client (downlink) or into the
// uplink pipe. It takes ownership of incoming MultiBuffers just like any other
// buf.Writer.
type throttleWriter struct {
	buf.Writer
	ctx      context.Context
	limiter  *speedlimit.Limiter
	done     chan struct{}
	stopOnce sync.Once
}

func newThrottleWriter(ctx context.Context, writer buf.Writer, limiter *speedlimit.Limiter) *throttleWriter {
	return &throttleWriter{
		Writer:  writer,
		ctx:     ctx,
		limiter: limiter,
		done:    make(chan struct{}),
	}
}

func (w *throttleWriter) stop() {
	w.stopOnce.Do(func() { close(w.done) })
}

func (w *throttleWriter) WriteMultiBuffer(mb buf.MultiBuffer) error {
	if mb.IsEmpty() {
		return w.Writer.WriteMultiBuffer(mb)
	}
	if err := w.limiter.Wait(w.ctx, w.done, int(mb.Len())); err != nil {
		buf.ReleaseMulti(mb)
		return err
	}
	return w.Writer.WriteMultiBuffer(mb)
}

func (w *throttleWriter) Close() error {
	w.stop()
	return common.Close(w.Writer)
}

func (w *throttleWriter) Interrupt() {
	w.stop()
	common.Interrupt(w.Writer)
}

// throttleReader paces data read from the client (uplink).
type throttleReader struct {
	buf.Reader
	ctx      context.Context
	limiter  *speedlimit.Limiter
	done     chan struct{}
	stopOnce sync.Once
}

func newThrottleReader(ctx context.Context, reader buf.Reader, limiter *speedlimit.Limiter) *throttleReader {
	return &throttleReader{
		Reader:  reader,
		ctx:     ctx,
		limiter: limiter,
		done:    make(chan struct{}),
	}
}

func (r *throttleReader) stop() {
	r.stopOnce.Do(func() { close(r.done) })
}

func (r *throttleReader) consume(mb buf.MultiBuffer) (buf.MultiBuffer, error) {
	if mb.IsEmpty() {
		return mb, nil
	}
	if err := r.limiter.Wait(r.ctx, r.done, int(mb.Len())); err != nil {
		buf.ReleaseMulti(mb)
		return nil, err
	}
	return mb, nil
}

func (r *throttleReader) ReadMultiBuffer() (buf.MultiBuffer, error) {
	mb, err := r.Reader.ReadMultiBuffer()
	if mb, werr := r.consume(mb); werr != nil {
		return nil, werr
	} else {
		return mb, err
	}
}

// ReadMultiBufferTimeout keeps throttleReader usable as a buf.TimeoutReader
// (the dispatcher sniffer type-asserts the wrapped link reader to that).
func (r *throttleReader) ReadMultiBufferTimeout(duration time.Duration) (buf.MultiBuffer, error) {
	reader, ok := r.Reader.(buf.TimeoutReader)
	if !ok {
		return r.ReadMultiBuffer()
	}
	mb, err := reader.ReadMultiBufferTimeout(duration)
	if mb, werr := r.consume(mb); werr != nil {
		return nil, werr
	} else {
		return mb, err
	}
}

func (r *throttleReader) Interrupt() {
	r.stop()
	common.Interrupt(r.Reader)
}
