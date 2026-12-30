package dispatch

import (
	"net/http"
)

// Handshake runs one connection upgrade through the queue: it waits for a send
// slot, counts the call and hands dial the headers to send. A rate limit or 502
// pauses all requests, so the caller's next try waits its turn. It never
// retries: that is the caller's job. Never log or expose the headers.
func (d *Dispatcher) Handshake(req *http.Request, dial func(http.Header) (*http.Response, error)) error {
	ctx := req.Context()
	tok, stored, err := d.token(ctx, req)
	if err != nil {
		return err
	}
	if err := d.acquire(ctx, PriorityFrom(ctx), false); err != nil {
		return err
	}
	out, err := d.prepare(req, tok, 1)
	if err != nil {
		return err
	}
	d.count(ctx)
	resp, err := dial(out.Header) //nolint:bodyclose // the dialer owns the body
	if resp == nil {
		return err
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		d.pause(rateLimitWait(resp.Header, d.clk.Now()))
	case resp.StatusCode == http.StatusBadGateway:
		d.pause(badGatewayPauses[0])
	case resp.StatusCode == http.StatusUnauthorized && stored && d.onUnauthorized != nil:
		d.onUnauthorized()
	}
	return err
}
