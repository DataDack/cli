package cli

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/DataDack/ddack-cli/internal/api"
	"github.com/DataDack/ddack-cli/internal/catalog"
)

const waitEvery = 3 * time.Second

// inTransition are the statuses that will change by themselves.
var inTransition = map[string]bool{
	"pending": true, "creating": true, "provisioning": true, "starting": true, "stopping": true,
	"rebooting": true, "terminating": true, "deleting": true, "reverting": true, "attaching": true,
	"detaching": true, "resizing": true, "updating": true, "queued": true, "in_progress": true,
}

var gone = map[string]bool{"deleted": true, "terminated": true}

func text(m map[string]any, k string) string { s, _ := m[k].(string); return s }

// waitDone follows a write until its work has settled. A response that names a
// durable operation is followed by that operation, which reports why it
// failed; the resource's own status is watched after that, or instead.
func (a *App) waitDone(ctx context.Context, k *call, args map[string]any, account string, out any) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, k.waitTimeout)
	defer cancel()
	m, _ := out.(map[string]any)

	op := text(m, "operation_id")
	onOperation := k.t.Name == "retry-operation" || k.t.Name == "cancel-operation"
	if onOperation {
		op = target(k.t, args)
	}
	if strings.Trim(op, "0-") == "" { // absent, or the zero UUID
		op = ""
	}
	if op != "" {
		if err := a.waitOperation(ctx, op, account, k.t.Name == "cancel-operation"); err != nil {
			return nil, err
		}
	}

	path := resourcePath(k.t, args, m)
	if path == "" || onOperation {
		if op == "" {
			a.say("This command has nothing to wait for.")
		}
		return out, nil
	}
	deleting := k.t.Method == "DELETE" && strings.Count(k.t.Request.URL, "{") == 1
	want, last := k.t.WaitTarget(args), ""
	for {
		resp, err := a.client.Do(ctx, api.Request{Method: "GET", Path: path, Account: account})
		if err != nil {
			var ae *api.Error
			if deleting && errors.As(err, &ae) && ae.Status == 404 {
				return out, nil
			}
			return nil, waitFailed(ctx, err)
		}
		cur, _ := catalog.Decode(resp.Status, resp.Raw, "data").(map[string]any)
		status := first(text(cur, "status"), text(cur, "state"))
		if status != last {
			a.say("Status: %s", status)
			last = status
		}
		switch {
		case status == "":
			a.say("It reports no status to wait for.")
			return out, nil
		case status == "failed" || status == "error":
			reason := first(text(cur, "provision_error"), text(cur, "error"), "no reason given")
			return nil, fail(ExitWait, fmt.Errorf("it ended in status %s: %s", status, reason))
		case deleting:
			if gone[status] {
				return out, nil
			}
		case want != "":
			if status == want {
				return cur, nil
			}
		case !inTransition[status]:
			return cur, nil
		}
		if err := a.client.Sleep(ctx, waitEvery); err != nil {
			return nil, waitFailed(ctx, err)
		}
	}
}

func (a *App) waitOperation(ctx context.Context, id, account string, cancelling bool) error {
	last := ""
	for {
		resp, err := a.client.Do(ctx, api.Request{Method: "GET", Path: "/api/v1/compute/operations/" + url.PathEscape(id), Account: account})
		if err != nil {
			return waitFailed(ctx, err)
		}
		d, _ := catalog.Decode(resp.Status, resp.Raw, "data").(map[string]any)
		if inner, ok := d["operation"].(map[string]any); ok {
			d = inner
		}
		state := text(d, "state")
		if now := strings.TrimSpace(state + " " + text(d, "phase")); now != last {
			a.say("Operation %s: %s", id, now)
			last = now
		}
		switch state {
		case "succeeded":
			return nil
		case "cancelled":
			if cancelling {
				return nil
			}
			return fail(ExitWait, fmt.Errorf("operation %s was cancelled", id))
		case "superseded":
			return fail(ExitWait, fmt.Errorf("operation %s was replaced by a newer change to the same resource", id))
		case "failed":
			return fail(ExitWait, fmt.Errorf("operation %s failed: %s", id, first(text(d, "error"), "no reason given")))
		case "pending", "running", "waiting", "parked":
		default:
			return fail(ExitWait, fmt.Errorf("operation %s is in an unknown state %q", id, state))
		}
		if err := a.client.Sleep(ctx, waitEvery); err != nil {
			return waitFailed(ctx, err)
		}
	}
}

func waitFailed(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fail(ExitWait, errors.New("still not finished when --wait-timeout ran out; the work carries on"))
	}
	return classify(err)
}

// resourcePath is the read that shows what a write acted on, or "".
func resourcePath(t *catalog.Tool, args, created map[string]any) string {
	get, segs, collection := t.Getter()
	if get == nil {
		return ""
	}
	if collection {
		id := text(created, "id")
		if id == "" {
			return ""
		}
		return t.Request.URL + "/" + url.PathEscape(id)
	}
	r, err := catalog.Build(&catalog.Spec{Method: "GET", URL: strings.Join(strings.Split(t.Request.URL, "/")[:segs], "/")}, args)
	if err != nil {
		return ""
	}
	return r.Path
}
