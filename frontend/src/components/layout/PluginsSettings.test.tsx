import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { PluginsSettings } from "./PluginsSettings";
import { SystemDialogs } from "../common/SystemDialogs";
import { resetCodexPluginStoreForTest } from "../../store/useCodexPluginStore";
import type { CodexPlugin, CodexPluginDetail, CodexPluginJob, CodexPluginsPayload } from "../../transport/types";

const apiFetch = vi.fn();
vi.mock("../../lib/runtime", () => ({
  apiFetch: (...args: unknown[]) => apiFetch(...args),
}));

const sample: CodexPlugin = {
  id: "sample@probe-market",
  name: "sample",
  version: "1.2.0",
  installed: false,
  enabled: false,
  install_policy: "AVAILABLE",
  auth_policy: "ON_INSTALL",
  availability: "AVAILABLE",
  source: { type: "local", path: "/tmp/market/plugins/sample" },
  keywords: ["demo"],
  marketplace_name: "probe-market",
  marketplace_path: "/tmp/market/.agents/plugins/marketplace.json",
  interface: {
    display_name: "Sample Plugin",
    short_description: "A sample plugin",
    developer_name: "Dev",
    category: "tools",
    capabilities: ["skills"],
    website_url: "https://example.com/plugin",
  },
};

const installed: CodexPlugin = {
  ...sample,
  id: "installed@probe-market",
  name: "installed",
  installed: true,
  enabled: true,
  source: { type: "git", url: "https://example.com/plugins.git", ref: "main" },
  interface: { ...sample.interface!, display_name: "Installed Plugin" },
};

const DATA: CodexPluginsPayload = {
  marketplaces: [{ name: "probe-market", path: sample.marketplace_path, display_name: "Probe Market", plugins: [sample, installed] }],
  installed: [installed],
  marketplace_load_errors: [],
  featured_plugin_ids: [],
  job: null,
};

const DETAIL: CodexPluginDetail = {
  marketplace_name: "probe-market",
  marketplace_path: sample.marketplace_path,
  plugin: sample,
  description: "Full plugin description",
  skills: [{ name: "sample:hello", description: "Say hello", enabled: true }],
  hooks: [{ key: "hook-1", event_name: "preToolUse" }],
  apps: [{ id: "app-1", name: "Example App", description: "app desc", category: "tools" }],
  mcp_servers: ["probe-mcp"],
  scheduled_tasks: [{ key: "task-1", name: "Daily probe" }],
};

function jobDone(over: Partial<CodexPluginJob> = {}): CodexPluginJob {
  return {
    id: "j1",
    kind: "install",
    phase: "done",
    message: "插件已安装",
    started_at: "2026-01-01T00:00:00Z",
    ...over,
  };
}

let listData: CodexPluginsPayload;
let currentJob: CodexPluginJob | null;
let detailData: CodexPluginDetail;

beforeEach(() => {
  resetCodexPluginStoreForTest();
  listData = structuredClone(DATA);
  currentJob = null;
  detailData = DETAIL;
  apiFetch.mockReset();
  apiFetch.mockImplementation((path: string, init?: RequestInit) => {
    if (path === "/api/codex/plugins" || path.startsWith("/api/codex/plugins?")) {
      return Promise.resolve({ ...listData, job: currentJob });
    }
    if (path === "/api/codex/plugins/job") return Promise.resolve({ job: currentJob });
    if (path.startsWith("/api/codex/plugins/detail")) return Promise.resolve(detailData);
    if (path.startsWith("/api/codex/plugins/search")) {
      return Promise.resolve({
        items: [{ plugin: sample, marketplace_name: "probe-market", marketplace_path: sample.marketplace_path }],
        next_cursor: "",
      });
    }
    if (path === "/api/codex/plugins/marketplace") {
      const body = JSON.parse(String(init?.body ?? "{}"));
      currentJob = jobDone({ kind: body.action === "add" ? "marketplace-add" : "marketplace-remove", message: "市场已添加", marketplace_name: "probe-market" });
      return Promise.resolve({ job: { id: "j1", kind: "marketplace-add", phase: "running", started_at: "2026-01-01T00:00:00Z" } });
    }
    if (path === "/api/codex/plugins/install") {
      currentJob = jobDone({
        message: "插件已安装",
        warning: "有 1 个应用仍需在 Codex 中完成授权",
        apps_needing_auth: [{ id: "app-1", name: "Example App" }],
      });
      return Promise.resolve({ job: { id: "j1", kind: "install", phase: "running", target: "sample", started_at: "2026-01-01T00:00:00Z" } });
    }
    if (path === "/api/codex/plugins/enabled") {
      const body = JSON.parse(String(init?.body ?? "{}"));
      currentJob = jobDone({ kind: body.enabled ? "enable" : "disable", message: body.enabled ? "插件已启用" : "插件已停用" });
      if (!body.enabled) {
        listData = {
          ...listData,
          installed: listData.installed.map((p) => (p.id === installed.id ? { ...p, enabled: false } : p)),
          marketplaces: listData.marketplaces.map((m) => ({
            ...m,
            plugins: m.plugins.map((p) => (p.id === installed.id ? { ...p, enabled: false } : p)),
          })),
        };
      }
      return Promise.resolve({ job: { id: "j1", kind: body.enabled ? "enable" : "disable", phase: "running", started_at: "2026-01-01T00:00:00Z" } });
    }
    if (path === "/api/codex/plugins/uninstall") {
      currentJob = jobDone({ kind: "uninstall", message: "插件已卸载" });
      return Promise.resolve({ job: { id: "j1", kind: "uninstall", phase: "running", started_at: "2026-01-01T00:00:00Z" } });
    }
    return Promise.resolve({});
  });
});

function renderPage() {
  return render(
    <>
      <PluginsSettings cwd="/ws" />
      <SystemDialogs />
    </>,
  );
}

describe("PluginsSettings", () => {
  it("默认显示已安装页签，并可确认后停用插件", async () => {
    renderPage();
    expect(await screen.findByRole("tab", { name: /已安装/ })).toHaveAttribute("aria-selected", "true");
    expect(await screen.findByText("Installed Plugin")).toBeTruthy();
    expect(screen.getByTitle("installed@probe-market")).toBeTruthy();
    expect(screen.getByText("@probe-market")).toBeTruthy();

    fireEvent.click(screen.getByRole("switch", { name: "停用「Installed Plugin」" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("停用插件「Installed Plugin」？")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "停用" }));

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        "/api/codex/plugins/enabled",
        expect.objectContaining({ body: JSON.stringify({ plugin_id: installed.id, enabled: false }) }),
      );
    });
    await waitFor(() => {
      expect(screen.getByRole("switch", { name: "启用「Installed Plugin」" })).toHaveAttribute("aria-checked", "false");
    });
  });

  it("市场页签默认收起来源，搜索后可安装并提示需授权的应用", async () => {
    renderPage();
    await screen.findByText("Installed Plugin");
    fireEvent.click(screen.getByRole("tab", { name: /插件市场/ }));
    expect(screen.getByPlaceholderText("搜索插件名或说明")).toBeTruthy();
    expect(screen.queryByText("Probe Market")).toBeNull();
    expect(screen.getAllByRole("button", { name: "安装" })).toHaveLength(1);

    fireEvent.click(await screen.findByRole("button", { name: "市场来源（1）" }));
    expect(await screen.findByText("Probe Market")).toBeTruthy();
    expect(screen.getByPlaceholderText("例如 /vol1/plugins/market 或 owner/repo")).toBeTruthy();
    expect(screen.getByLabelText("Git ref（可选）")).toBeTruthy();

    const search = screen.getByPlaceholderText("搜索插件名或说明");
    fireEvent.change(search, { target: { value: "sam" } });
    await waitFor(
      () => {
        expect(apiFetch).toHaveBeenCalledWith(expect.stringMatching(/^\/api\/codex\/plugins\/search\?q=sam&limit=20$/));
      },
      { timeout: 1000 },
    );
    expect(await screen.findByText("Sample Plugin")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "安装" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("sample@probe-market")).toBeTruthy();
    expect(within(dialog).getByText("Codex 用户配置")).toBeTruthy();
    expect(within(dialog).getByText(/只装你信任的来源/)).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "安装" }));

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        "/api/codex/plugins/install",
        expect.objectContaining({
          body: JSON.stringify({
            plugin_name: "sample",
            marketplace_path: sample.marketplace_path,
            remote_marketplace_name: "",
          }),
        }),
      );
    });
    expect(await screen.findByText(/以下应用仍需在 Codex 中完成授权/)).toBeTruthy();
    expect(screen.getByText("Example App")).toBeTruthy();
  });

  it("插件详情是页内视图，展示组件清单并能返回", async () => {
    renderPage();
    await screen.findByText("Installed Plugin");
    fireEvent.click(screen.getByRole("tab", { name: /插件市场/ }));
    fireEvent.click(await screen.findByRole("button", { name: "查看「Sample Plugin」详情" }));

    expect(await screen.findByText("Full plugin description")).toBeTruthy();
    expect(screen.getByText("sample@probe-market")).toBeTruthy();
    expect(screen.getByText("sample:hello")).toBeTruthy();
    expect(screen.getByText("hook-1")).toBeTruthy();
    expect(screen.getByText("probe-mcp")).toBeTruthy();
    expect(screen.getByText("Example App")).toBeTruthy();
    expect(screen.getByText("Daily probe")).toBeTruthy();
    expect(screen.getByRole("link", { name: /官网/ })).toHaveAttribute("href", "https://example.com/plugin");

    fireEvent.click(screen.getByRole("button", { name: "返回" }));
    expect(await screen.findByRole("tab", { name: /已安装/ })).toBeTruthy();
  });

  it("已安装插件从详情页确认卸载，详情页不提供启停与更新", async () => {
    detailData = {
      ...DETAIL,
      plugin: installed,
      marketplace_name: "probe-market",
      marketplace_path: installed.marketplace_path,
    };
    renderPage();
    await screen.findByText("Installed Plugin");
    fireEvent.click(screen.getByRole("button", { name: "查看「Installed Plugin」详情" }));
    expect(await screen.findByText("installed@probe-market")).toBeTruthy();
    expect(screen.queryByRole("switch")).toBeNull();
    expect(screen.queryByRole("button", { name: /停用|启用|更新|重装/ })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "卸载" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("卸载插件「Installed Plugin」？")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "卸载" }));
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        "/api/codex/plugins/uninstall",
        expect.objectContaining({ body: JSON.stringify({ plugin_id: installed.id }) }),
      );
    });
  });

  it("添加非本地市场需要二次确认，并保留可选 Git ref", async () => {
    renderPage();
    await screen.findByText("Installed Plugin");
    fireEvent.click(screen.getByRole("tab", { name: /插件市场/ }));
    fireEvent.click(await screen.findByRole("button", { name: "市场来源（1）" }));
    const source = screen.getByPlaceholderText("例如 /vol1/plugins/market 或 owner/repo");
    fireEvent.change(source, { target: { value: "owner/repo" } });
    fireEvent.change(screen.getByLabelText("Git ref（可选）"), { target: { value: "dev" } });
    fireEvent.click(screen.getByRole("button", { name: "添加" }));
    const confirm = await screen.findByText("添加非本地插件市场？");
    const confirmDialog = confirm.closest("[role='dialog']");
    expect(confirmDialog).not.toBeNull();
    fireEvent.click(within(confirmDialog as HTMLElement).getByRole("button", { name: "继续添加" }));
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        "/api/codex/plugins/marketplace",
        expect.objectContaining({
          body: JSON.stringify({ action: "add", source: "owner/repo", ref: "dev", sparse_paths: [] }),
        }),
      );
    });
  });

  it("市场加载错误与任务失败都显示在页面上", async () => {
    listData = {
      ...listData,
      marketplace_load_errors: [{ marketplace_path: "/tmp/bad/marketplace.json", message: "bad json" }],
    };
    currentJob = jobDone({ phase: "error", kind: "install", error: "插件操作失败，请检查来源、网络或 Codex 配置后重试" });
    renderPage();
    expect(await screen.findByText("部分市场加载失败")).toBeTruthy();
    expect(screen.getByText("/tmp/bad/marketplace.json")).toBeTruthy();
    expect(screen.getByText(/插件操作失败/)).toBeTruthy();
  });
});
