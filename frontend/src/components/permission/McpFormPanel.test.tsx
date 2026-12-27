import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { McpFormPanel } from "./McpFormPanel";
import type { PermissionPayload } from "../../transport/types";

function perm(input: unknown = { server: "demo", message: "请填写", schema: { type: "object", properties: { a: { type: "string" } } } }): PermissionPayload {
  return {
    request_id: "r1",
    tool_name: "McpForm",
    display_name: "MCP 表单",
    description: "请填写",
    input,
  };
}

describe("McpFormPanel", () => {
  it("提交合法 JSON 对象并回传 content", () => {
    const onReply = vi.fn();
    render(<McpFormPanel perm={perm()} onReply={onReply} />);
    expect(screen.getByRole("dialog", { name: "MCP 表单" })).toBeInTheDocument();
    expect(screen.getByText("demo")).toBeInTheDocument();
    const textarea = screen.getByRole("textbox");
    fireEvent.change(textarea, { target: { value: '{"a":"hello"}' } });
    fireEvent.click(screen.getByRole("button", { name: "提交回答" }));
    expect(onReply).toHaveBeenCalledWith({ allow: true, updatedInput: { content: { a: "hello" } } });
  });

  it("非法 JSON 或非对象时拒绝提交并显示错误", () => {
    const onReply = vi.fn();
    render(<McpFormPanel perm={perm()} onReply={onReply} />);
    const textarea = screen.getByRole("textbox");
    fireEvent.change(textarea, { target: { value: "not json" } });
    fireEvent.click(screen.getByRole("button", { name: "提交回答" }));
    expect(onReply).not.toHaveBeenCalled();
    expect(screen.getByRole("status")).toHaveTextContent("JSON 解析失败");
    fireEvent.change(textarea, { target: { value: "[1,2]" } });
    fireEvent.click(screen.getByRole("button", { name: "提交回答" }));
    expect(onReply).not.toHaveBeenCalled();
    expect(screen.getByRole("status")).toHaveTextContent("必须是 JSON 对象");
  });

  it("拒绝时回传 allow:false 与 message", () => {
    const onReply = vi.fn();
    render(<McpFormPanel perm={perm()} onReply={onReply} />);
    fireEvent.click(screen.getByRole("button", { name: "拒绝" }));
    expect(onReply).toHaveBeenCalledWith({ allow: false, message: "用户拒绝" });
  });
});
