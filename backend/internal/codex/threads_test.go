package codex

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestListThreadsPaginatesAndMarksArchived(t *testing.T) {
	var calls []map[string]any
	req := func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method != "thread/list" {
			t.Fatalf("method = %q", method)
		}
		m := params.(map[string]any)
		calls = append(calls, m)
		if m["cursor"] == nil {
			return json.RawMessage(`{"data":[{"id":"t1","name":"第一","source":"cli","archived":false}],"nextCursor":"c1"}`), nil
		}
		if m["cursor"] != "c1" {
			t.Fatalf("cursor = %v", m["cursor"])
		}
		return json.RawMessage(`{"data":[{"id":"t2","source":{"custom":"x"},"archived":true}],"nextCursor":null}`), nil
	}
	got, err := listThreads(context.Background(), req, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "t1" || got[1].ID != "t2" {
		t.Fatalf("threads = %+v", got)
	}
	if !got[0].Archived || !got[1].Archived {
		t.Fatalf("archived 标记未按查询条件补上: %+v", got)
	}
	if got[0].SourceKind() != "cli" || got[1].SourceKind() != "custom" {
		t.Fatalf("SourceKind = %q / %q", got[0].SourceKind(), got[1].SourceKind())
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %d", len(calls))
	}
	for _, c := range calls {
		if c["archived"] != true || c["limit"] != threadListPageLimit || c["useStateDbOnly"] != true {
			t.Fatalf("thread/list 参数不对: %+v", c)
		}
		sk, _ := c["sourceKinds"].([]string)
		if len(sk) == 0 {
			t.Fatalf("缺少 sourceKinds: %+v", c)
		}
	}
}

func TestListThreadsDetectsCursorLoop(t *testing.T) {
	req := func(context.Context, string, any) (json.RawMessage, error) {
		return json.RawMessage(`{"data":[],"nextCursor":"same"}`), nil
	}
	if _, err := listThreads(context.Background(), req, false); err == nil {
		t.Fatal("重复游标应报错")
	}
}

func TestListThreadTurnsAndItemsPaginate(t *testing.T) {
	var turnCalls, itemCalls int
	req := func(_ context.Context, method string, params any) (json.RawMessage, error) {
		m := params.(map[string]any)
		switch method {
		case "thread/turns/list":
			turnCalls++
			if m["threadId"] != "t1" || m["itemsView"] != "notLoaded" || m["sortDirection"] != "asc" {
				t.Fatalf("turns params = %+v", m)
			}
			if m["cursor"] == nil {
				return json.RawMessage(`{"data":[{"id":"turn-1","startedAt":10}],"nextCursor":"tc1"}`), nil
			}
			return json.RawMessage(`{"data":[{"id":"turn-2","startedAt":20}],"nextCursor":""}`), nil
		case "thread/items/list":
			itemCalls++
			if m["threadId"] != "t1" || m["sortDirection"] != "asc" {
				t.Fatalf("items params = %+v", m)
			}
			if m["cursor"] == nil {
				return json.RawMessage(`{"data":[{"turnId":"turn-1","item":{"type":"userMessage","id":"i1","content":[{"type":"text","text":"hi"}]},"startedAtMs":1000}],"nextCursor":"ic1"}`), nil
			}
			return json.RawMessage(`{"data":[{"turnId":"turn-1","item":{"type":"agentMessage","id":"i2","text":"yo"}}],"nextCursor":null}`), nil
		default:
			t.Fatalf("unexpected method %q", method)
			return nil, nil
		}
	}
	turns, err := listThreadTurns(context.Background(), req, "t1")
	if err != nil || len(turns) != 2 || turns[1].ID != "turn-2" || turnCalls != 2 {
		t.Fatalf("turns = %+v, calls=%d, err=%v", turns, turnCalls, err)
	}
	items, err := listThreadItems(context.Background(), req, "t1")
	if err != nil || len(items) != 2 || items[0].TurnID != "turn-1" || itemCalls != 2 {
		t.Fatalf("items = %+v, calls=%d, err=%v", items, itemCalls, err)
	}
}

func TestThreadSummarySourceKind(t *testing.T) {
	cases := map[string]string{
		`""`:                 "",
		`null`:               "",
		`"cli"`:              "cli",
		`{"custom":"foo"}`:   "custom",
		`{"subAgent":{}}`:    "subAgent",
		`{"unknown":"x"}`:    "",
		`["not","an","obj"]`: "",
	}
	for raw, want := range cases {
		got := (ThreadSummary{Source: json.RawMessage(raw)}).SourceKind()
		if got != want {
			t.Fatalf("SourceKind(%s) = %q, want %q", raw, got, want)
		}
	}
}

func TestThreadExistsViaThreadRead(t *testing.T) {
	req := func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method != "thread/read" {
			t.Fatalf("method = %q", method)
		}
		m := params.(map[string]any)
		if m["threadId"] != "thread-1" {
			t.Fatalf("params = %+v", m)
		}
		return json.RawMessage(`{"thread":{"id":"thread-1"}}`), nil
	}
	ok, err := threadExists(context.Background(), req, "thread-1")
	if err != nil || !ok {
		t.Fatalf("exists = %v, %v", ok, err)
	}

	notFound := func(context.Context, string, any) (json.RawMessage, error) {
		return nil, errors.New("codex app-server: thread not loaded: thread-1 (code -32600)")
	}
	ok, err = threadExists(context.Background(), notFound, "thread-1")
	if err != nil || ok {
		t.Fatalf("not found = %v, %v", ok, err)
	}

	otherErr := func(context.Context, string, any) (json.RawMessage, error) {
		return nil, errors.New("connection reset")
	}
	if _, err := threadExists(context.Background(), otherErr, "thread-1"); err == nil {
		t.Fatal("非 not-found 错误必须返回给调用方，不能当成 Thread 缺失")
	}
}
