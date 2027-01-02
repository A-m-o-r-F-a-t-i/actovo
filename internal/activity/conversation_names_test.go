package activity

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func Test113BatchNamePreservesNewerManualNamesAndDeletion(t *testing.T) {
	r, err := NewConversationRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	create := func(host string) Conversation {
		t.Helper()
		item, err := r.Resolve(WithSource(context.Background(), Source{Principal: "test", HostConversationID: host}))
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	a, b := create("batch-a"), create("batch-b")
	proposals := map[string]AutomaticTitle{a.ID: {Title: "Old proposal", Source: "task"}, b.ID: {Title: "Old deleted proposal", Source: "task"}}
	if _, err := r.Manage(context.Background(), a.ID, MetadataChange{Action: "rename", Title: "用户新名称"}); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"trash", "delete"} {
		if _, err := r.Manage(context.Background(), b.ID, MetadataChange{Action: action}); err != nil {
			t.Fatal(err)
		}
	}
	resolved, err := r.AutoNameBatch(context.Background(), proposals)
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved) != 1 || resolved[a.ID].Title != "用户新名称" || resolved[a.ID].TitleSource != "manual" {
		t.Fatalf("Stale proposal overrode a newer action: %+v", resolved)
	}
	reopened, err := NewConversationRegistry(r.root)
	if err != nil {
		t.Fatal(err)
	}
	if deleted, err := reopened.IsDeleted(context.Background(), b.ID); err != nil || !deleted {
		t.Fatal("Deletion was lost", err)
	}
}

func Test113CancelledBatchNamingDoesNotWrite(t *testing.T) {
	r, err := NewConversationRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item, err := r.Resolve(WithSource(context.Background(), Source{HostConversationID: "cancelled-batch"}))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(r.root, "conversations.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = r.AutoNameBatch(ctx, map[string]AutomaticTitle{item.ID: {Title: "Not saved", Source: "task"}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Cancelled update returned %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("Cancelled request changed registry", err)
	}
}

func TestConversationModelTitleKeepsFirstProposalAndYieldsToHostAndManual(t *testing.T) {
	r, err := NewConversationRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := Source{Principal: "test", HostConversationID: "model-title"}
	ctx := WithSource(context.Background(), source)
	item, err := r.Resolve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	outcomes := make(chan error, 2)
	for _, title := range []string{"检查工作区", "检查工具"} {
		go func() {
			<-start
			outcomes <- r.AutoName(ctx, item.ID, title, "model")
		}()
	}
	close(start)
	for range 2 {
		if err := <-outcomes; err != nil {
			t.Fatal(err)
		}
	}
	first, err := r.Get(ctx, item.ID)
	if err != nil || first.TitleSource != "model" || first.Title != "检查工作区" && first.Title != "检查工具" {
		t.Fatalf("first model title missing: %+v %v", first, err)
	}
	if _, err := r.AutoNameBatch(ctx, map[string]AutomaticTitle{item.ID: {Title: "任务标题", Source: "task"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.AutoName(ctx, item.ID, "后来的模型标题", "model"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Get(ctx, item.ID); err != nil || got.Title != first.Title {
		t.Fatalf("first model title was replaced: %+v %v", got, err)
	}
	source.HostTitle = "宿主标题"
	ctx = WithSource(ctx, source)
	if got, err := r.Resolve(ctx); err != nil || got.TitleSource != "host" || got.Title != source.HostTitle {
		t.Fatalf("host title did not replace model title: %+v %v", got, err)
	}
	if _, err := r.Manage(ctx, item.ID, MetadataChange{Action: "rename", Title: "手动标题"}); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Resolve(ctx); err != nil || got.TitleSource != "manual" || got.Title != "手动标题" {
		t.Fatalf("host title replaced manual title: %+v %v", got, err)
	}
}
