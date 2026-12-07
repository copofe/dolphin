package upstream

import (
	"context"
	"testing"
)

func TestArch2StreamPoolSeparatesKeysAndDialsAfterPoison(t *testing.T) {
	for _, test := range []string{"credential", "deployment", "endpoint", "operation", "unknown cancel", "unread tail", "unclean finish", "task limit"} {
		t.Run(test, func(t *testing.T) {
			pool := NewStreamPool(nil)
			t.Cleanup(pool.Close)
			key := PoolKey{DeploymentID: "d", Endpoint: "wss://fixture", CredFingerprint: "cred", Op: "tts"}
			next := key
			old := &testIdleSocket{}
			first, err := pool.Acquire(t.Context(), key, func(context.Context) (Socket, error) { return old, nil })
			if err != nil {
				t.Fatal(err)
			}
			v := ReleaseVerdict{Key: key, DeploymentAllowsReuse: true, DescriptorAllowsReuse: true, CleanFinished: true, CancelState: "na", MaxReuseTasks: 2}
			switch test {
			case "credential":
				next.CredFingerprint = "another"
			case "deployment":
				next.DeploymentID = "another"
			case "endpoint":
				next.Endpoint = "wss://another"
			case "operation":
				next.Op = "asr"
			case "unknown cancel":
				v.CancelState = "unknown"
			case "unread tail":
				old.unread = 64
			case "unclean finish":
				v.CleanFinished = false
			case "task limit":
				pool.Release(first, v)
				first, err = pool.Acquire(t.Context(), key, func(context.Context) (Socket, error) {
					t.Error("clean first task should reuse the original socket")
					return &testIdleSocket{}, nil
				})
				if err != nil || !first.Reused() {
					t.Fatalf("second task: %v", err)
				}
			}
			pool.Release(first, v)
			wantClosed := 0
			if next == key {
				wantClosed = 1
			}
			if old.closed != wantClosed {
				t.Errorf("original socket CloseNow calls=%d want=%d", old.closed, wantClosed)
			}
			newSocket := &testIdleSocket{}
			task, err := pool.Acquire(t.Context(), next, func(context.Context) (Socket, error) { return newSocket, nil })
			if err != nil {
				t.Fatal(err)
			}
			defer task.CloseNow()
			if task.Reused() || task.socket != newSocket {
				t.Error("next task received the previous socket")
			}
		})
	}
}
