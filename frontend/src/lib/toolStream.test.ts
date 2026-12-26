import { beforeEach, describe, expect, it } from "vitest";
import { applyCLI, __resetIds } from "./normalize";
import type { Item, ToolItem } from "./model";

function toolUse(id: string, name = "Bash", input: Record<string, unknown> = { command: "ls" }): unknown {
  return { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id, name, input }] } };
}

function toolResult(id: string, content: string): unknown {
  return {
    type: "user",
    message: { role: "user", content: [{ type: "tool_result", tool_use_id: id, content }] },
  };
}

function toolOf(items: Item[], id: string): ToolItem {
  const it = items.find((x) => x.kind === "tool" && x.toolUseId === id);
  if (!it || it.kind !== "tool") throw new Error(`tool ${id} not found`);
  return it;
}

describe("Codex 流式工具输出", () => {
  beforeEach(() => __resetIds());

  it("tool_output 增量累积到 streamOutput，result 到达后清掉", () => {
    let items: Item[] = [];
    items = applyCLI(items, toolUse("tu1"));
    items = applyCLI(items, { type: "system", subtype: "tool_output", tool_use_id: "tu1", content: "line1\n" });
    items = applyCLI(items, { type: "system", subtype: "tool_output", tool_use_id: "tu1", content: "line2\n" });
    expect(items).toHaveLength(1);
    expect(toolOf(items, "tu1").streamOutput).toBe("line1\nline2\n");
    expect(toolOf(items, "tu1").result).toBeUndefined();

    items = applyCLI(items, toolResult("tu1", "line1\nline2\n"));
    expect(toolOf(items, "tu1").result).toBe("line1\nline2\n");
    expect(toolOf(items, "tu1").streamOutput).toBeUndefined();
  });

  it("未知 tool_use_id 的 tool_output 不产生新条目", () => {
    const items = applyCLI([], { type: "system", subtype: "tool_output", tool_use_id: "missing", content: "x" });
    expect(items).toHaveLength(0);
  });

  it("MCP 进度写到对应卡片的 progressNote 上", () => {
    let items: Item[] = [];
    items = applyCLI(items, toolUse("m1", "mcp__demo__slow", { q: "x" }));
    items = applyCLI(items, { type: "system", subtype: "tool_progress_note", tool_use_id: "m1", content: "抓取 2/5" });
    expect(toolOf(items, "m1").progressNote).toBe("抓取 2/5");
    expect(toolOf(items, "m1").result).toBeUndefined();
  });
});

describe("Codex usage 转录行", () => {
  beforeEach(() => __resetIds());

  it("空 content 的 usage-only assistant 行不产生消息条目", () => {
    const items = applyCLI([], {
      type: "assistant",
      message: {
        id: "msg_codex_usage_1",
        type: "message",
        role: "assistant",
        model: "codex",
        content: [],
        usage: { input_tokens: 10, output_tokens: 2, cache_read_input_tokens: 0 },
      },
    });
    expect(items).toHaveLength(0);
  });
});
