import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { McpServerAuth } from "./McpServerAuth";
import { useMcpStore } from "../../store/useMcpStore";
import type { McpServer } from "../../transport/types";

const apiFetch = vi.fn();
vi.mock("../../lib/runtime", () => ({
  apiFetch: (path: string, init?: unknown) => apiFetch(path, init),
  runtimeBase: () => "",
}));

const AUTH_URL = "https://auth.example.com/authorize?state=st-1";

const srv: McpServer = {
  name: "demo",
  scope: "user",
  type: "http",
  url: "https://mcp.example.com/mcp",
  disabled: false,
  config_path: "",
};

function reset(runtime: Record<string, unknown> = {}) {
  useMcpStore.setState({
    cwd: "",
    data: { user: [], project: [], project_root: "", user_path: "", project_path: "" },
    probes: {},
    error: null,
    busy: false,
    probing: null,
    runtime: runtime as never,
    authing: null,
  });
}

beforeEach(() => {
  apiFetch.mockReset();
  apiFetch.mockImplementation((path: string) => {
    if (path === "/api/mcp/auth") return Promise.resolve({ auth_url: AUTH_URL, state: "st-1" });
    if (path === "/api/mcp/status") return Promise.resolve({ servers: [{ name: "demo", status: "connected", tools: [{ name: "t" }] }] });
    if (path === "/api/mcp/auth/cancel") return Promise.resolve({ ok: true });
    return Promise.resolve({ ok: true });
  });
  vi.spyOn(window, "open").mockReturnValue(null);
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe("McpServerAuth", () => {
  it("没有活跃对话时提示先打开对话，不展示授权按钮", () => {
    reset();
    render(<McpServerAuth srv={srv} activeId={null} />);
    expect(screen.getByText("打开一条对话后可查看授权状态")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "授权" })).toBeNull();
  });

  it("needs-auth 时展示授权按钮，完成手动粘贴回调后刷新状态", async () => {
    reset({ demo: { name: "demo", status: "needs-auth" } });
    render(<McpServerAuth srv={srv} activeId="s1" />);
    expect(screen.getByText("需要授权")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "授权" }));
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/mcp/auth", expect.objectContaining({ method: "POST" })));
    // 新窗口被拦（window.open 返回 null）→ 展示可点的授权页链接 + 粘贴框。
    expect(await screen.findByRole("link", { name: "打开授权页" })).toHaveAttribute("href", AUTH_URL);
    fireEvent.change(screen.getByLabelText("回调链接"), {
      target: { value: "http://127.0.0.1:1234/callback?code=abc&state=st-1" },
    });
    fireEvent.click(screen.getByRole("button", { name: "完成授权" }));
    await waitFor(() =>
      expect(apiFetch).toHaveBeenCalledWith(
        "/api/mcp/auth/callback",
        expect.objectContaining({ method: "POST" }),
      ),
    );
    expect(await screen.findByText("授权已完成。")).toBeInTheDocument();
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/mcp/status?id=s1", undefined));
  });

  it("取消授权会通知后端结束登录子进程", async () => {
    reset({ demo: { name: "demo", status: "needs-auth" } });
    render(<McpServerAuth srv={srv} activeId="s1" />);
    fireEvent.click(screen.getByRole("button", { name: "授权" }));
    await screen.findByRole("button", { name: "取消" });
    fireEvent.click(screen.getByRole("button", { name: "取消" }));
    await waitFor(() =>
      expect(apiFetch).toHaveBeenCalledWith(
        "/api/mcp/auth/cancel",
        expect.objectContaining({ method: "POST", body: JSON.stringify({ id: "s1", name: "demo" }) }),
      ),
    );
    expect(screen.queryByLabelText("回调链接")).toBeNull();
  });

  it("已连接时展示工具数与登出按钮", async () => {
    reset({ demo: { name: "demo", status: "connected", tools: [{ name: "t" }, { name: "u" }] } });
    render(<McpServerAuth srv={srv} activeId="s1" />);
    expect(screen.getByText("已连接 · 2 个工具")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "登出" }));
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/mcp/logout", expect.objectContaining({ method: "POST" })));
  });
});
