package controllers

import (
	"context"
	"testing"
	"time"

	templatesv1alpha1 "github.com/kluctl/template-controller/api/v1alpha1"
	"k8s.io/apimachinery/pkg/watch"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
)

// watchClient hands out one fake watch per Watch call.
type watchClient struct {
	client.WithWatch
	started chan *watch.FakeWatcher
}

func (c *watchClient) Watch(context.Context, client.ObjectList, ...client.ListOption) (watch.Interface, error) {
	w := watch.NewFake()
	c.started <- w
	return w, nil
}

func newTestWatches(t *testing.T) (*watchesForTemplate, *watchClient, chan event.TypedGenericEvent[client.ObjectKey]) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	wu := &watchesUtil{
		watchesCtx: ctx,
		watchChan:  make(chan event.TypedGenericEvent[client.ObjectKey]),
		watches:    map[client.ObjectKey]*watchesForTemplate{},
	}
	c := &watchClient{started: make(chan *watch.FakeWatcher, 4)}
	wt := wu.getWatchesForTemplate(client.ObjectKey{Namespace: "ns", Name: "template"})
	wt.setClient(ctx, c, "")
	return wt, c, wu.watchChan
}

var testRef = templatesv1alpha1.ObjectRef{APIVersion: "v1", Kind: "ConfigMap", Namespace: "ns", Name: "input"}

func expectReconcile(t *testing.T, events chan event.TypedGenericEvent[client.ObjectKey]) {
	t.Helper()
	select {
	case e := <-events:
		if e.Object.Name != "template" {
			t.Fatalf("reconcile for unexpected template %v", e.Object)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("expected a reconcile of the template")
	}
}

// A watch that ends on its own (the API server closes every watch after its
// request timeout) must trigger a reconcile, and that reconcile must be able
// to start a new watch.
func TestEndedWatchIsRestarted(t *testing.T) {
	wt, c, events := newTestWatches(t)

	if _, err := wt.addWatchForObject(context.Background(), testRef); err != nil {
		t.Fatal(err)
	}
	first := <-c.started

	// Ending the watch from the server side closes its result channel.
	first.Stop()
	expectReconcile(t, events)

	if _, err := wt.addWatchForObject(context.Background(), testRef); err != nil {
		t.Fatal(err)
	}
	select {
	case second := <-c.started:
		go second.Modify(nil)
		expectReconcile(t, events)
	case <-time.After(5 * time.Second):
		t.Fatal("expected a new watch after the first one ended")
	}
}

// A watch removed because the template no longer refers to the object must
// not trigger a reconcile or come back.
func TestRemovedWatchStaysRemoved(t *testing.T) {
	wt, c, events := newTestWatches(t)

	if _, err := wt.addWatchForObject(context.Background(), testRef); err != nil {
		t.Fatal(err)
	}
	<-c.started

	wt.removeDeletedWatches(context.Background(), nil)

	select {
	case <-events:
		t.Fatal("a removed watch must not trigger a reconcile")
	case <-time.After(300 * time.Millisecond):
	}
	if len(wt.watches) != 0 {
		t.Fatalf("expected no watches, got %d", len(wt.watches))
	}
}
