import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { PluginsSettings } from "./PluginsSettings";
import { SystemDialogs } from "../common/SystemDialogs";
import { I18nProvider } from "../../lib/i18n";
import { resetCodexPluginStoreForTest } from "../../store/useCodexPluginStore";
import type {
  CodexPlugin,
  CodexPluginDetail,
  CodexPluginJob,
  CodexPluginsPayload,
  CodexPluginShareItem,
} from "../../transport/types";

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
  apps: [
    {
      id: "app-1",
      name: "Example App",
      description: "app desc",
      category: "tools",
      install_url: "https://chatgpt.com/apps/example",
    },
  ],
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
let shareItems: CodexPluginShareItem[];
let sharesAuthRequired: boolean;

beforeEach(() => {
  resetCodexPluginStoreForTest();
  listData = structuredClone(DATA);
  currentJob = null;
  detailData = DETAIL;
  shareItems = [];
  sharesAuthRequired = false;
  apiFetch.mockReset();
  apiFetch.mockImplementation((path: string, init?: RequestInit) => {
    if (path === "/api/codex/plugins" || path.startsWith("/api/codex/plugins?")) {
      return Promise.resolve({ ...listData, job: currentJob });
    }
    if (path === "/api/codex/plugins/job") return Promise.resolve({ job: currentJob });
    if (path.startsWith("/api/codex/plugins/shares")) {
      return Promise.resolve({ items: shareItems, auth_required: sharesAuthRequired });
    }
    if (path.startsWith("/api/codex/plugins/apps")) {
      return Promise.resolve({
        apps: [
          {
            id: "app-1",
            name: "Example App",
            description: "app desc",
            category: "tools",
            accessible: true,
          },
        ],
      });
    }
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
        warning: "有 1 个应用仍需完成授权",
        apps_needing_auth: [
          {
            id: "app-1",
            name: "Example App",
            description: "app desc",
            category: "tools",
            install_url: "https://chatgpt.com/apps/example",
          },
        ],
      });
      return Promise.resolve({ job: { id: "j1", kind: "install", phase: "running", target: "sample", started_at: "2026-01-01T00:00:00Z" } });
    }
    if (path === "/api/codex/plugins/share/save") {
      const body = JSON.parse(String(init?.body ?? "{}"));
      const update = Boolean(body.remote_plugin_id);
      currentJob = jobDone({
        kind: update ? "share-update" : "share-save",
        message: update ? "分享已更新" : "插件已分享",
        remote_plugin_id: "plugins_456",
        share_url: "https://chatgpt.example/plugins/share/456",
      });
      return Promise.resolve({
        job: { id: "j1", kind: update ? "share-update" : "share-save", phase: "running", started_at: "2026-01-01T00:00:00Z" },
      });
    }
    if (path === "/api/codex/plugins/share/targets") {
      currentJob = jobDone({ kind: "share-targets", message: "分享权限已更新" });
      return Promise.resolve({ job: { id: "j1", kind: "share-targets", phase: "running", started_at: "2026-01-01T00:00:00Z" } });
    }
    if (path === "/api/codex/plugins/share/checkout") {
      currentJob = jobDone({ kind: "share-checkout", message: "已检出共享插件到本地个人市场", marketplace_name: "Personal" });
      return Promise.resolve({ job: { id: "j1", kind: "share-checkout", phase: "running", started_at: "2026-01-01T00:00:00Z" } });
    }
    if (path === "/api/codex/plugins/share/delete") {
      currentJob = jobDone({ kind: "share-delete", message: "分享已删除" });
      return Promise.resolve({ job: { id: "j1", kind: "share-delete", phase: "running", started_at: "2026-01-01T00:00:00Z" } });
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

function renderPage(locale: "zh" | "en" = "zh") {
  return render(
    <I18nProvider locale={locale}>
      <PluginsSettings cwd="/ws" />
      <SystemDialogs />
    </I18nProvider>,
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
        expect(apiFetch).toHaveBeenCalledWith(expect.stringMatching(/^\/api\/codex\/plugins\/search\?q=sam&limit=20&cwd=%2Fws$/));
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
    expect(await screen.findByText(/以下应用仍需在 ChatGPT 应用页完成授权/)).toBeTruthy();
    expect(screen.getByText("Example App")).toBeTruthy();
    expect(screen.getByText(/app desc/)).toBeTruthy();
    expect(screen.getByText(/· tools/)).toBeTruthy();
    expect(screen.getByRole("link", { name: "打开授权页" })).toHaveAttribute(
      "href",
      "https://chatgpt.com/apps/example",
    );
    fireEvent.click(screen.getByRole("button", { name: /重新检查授权状态/ }));
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith("/api/codex/plugins/apps?ids=app-1&refresh=1");
    });
    expect(await screen.findByText("（已可用）")).toBeTruthy();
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
    expect(screen.queryByRole("button", { name: /分享/ })).toBeNull();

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

  it("详情页展示应用授权链接，并可创建分享", async () => {
    renderPage();
    await screen.findByText("Installed Plugin");
    fireEvent.click(screen.getByRole("tab", { name: /插件市场/ }));
    fireEvent.click(await screen.findByRole("button", { name: "查看「Sample Plugin」详情" }));

    expect(await screen.findByText("Full plugin description")).toBeTruthy();
    expect(screen.getByRole("link", { name: "打开授权页" })).toHaveAttribute(
      "href",
      "https://chatgpt.com/apps/example",
    );
    expect(await screen.findByText("可用")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "分享" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByRole("radio", { name: /私有/ })).toBeChecked();
    expect(within(dialog).getByRole("radio", { name: /列出（LISTED）/ })).toBeDisabled();
    fireEvent.click(within(dialog).getByRole("radio", { name: /未列出链接/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /高级：指定共享对象/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /添加共享对象/ }));
    fireEvent.change(within(dialog).getByLabelText("共享对象 ID"), { target: { value: "u1" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建分享" }));

    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        "/api/codex/plugins/share/save",
        expect.objectContaining({
          body: JSON.stringify({
            plugin_id: "sample@probe-market",
            cwd: "/ws",
            remote_plugin_id: "",
            discoverability: "UNLISTED",
            share_targets: [{ principal_type: "user", principal_id: "u1", role: "reader" }],
          }),
        }),
      );
    });
    expect(await screen.findByText("插件已分享")).toBeTruthy();
    expect(screen.getByRole("link", { name: "https://chatgpt.example/plugins/share/456" })).toBeTruthy();
  });

  it("分享页签未登录时显示 ChatGPT 账号登录引导", async () => {
    sharesAuthRequired = true;
    renderPage();
    await screen.findByText("Installed Plugin");
    fireEvent.click(screen.getByRole("tab", { name: /分享/ }));
    expect(await screen.findByText("插件分享需要 ChatGPT 官方账号登录")).toBeTruthy();
    expect(screen.getByText(/设置 → 模型/)).toBeTruthy();
  });

  it("未登录 ChatGPT 账号时提示登录、禁用详情页分享且本地市场仍可用", async () => {
    listData = { ...listData, auth_required: true };
    renderPage();
    await screen.findByText("Installed Plugin");
    expect(
      screen.getByText(/请到「设置 → 模型」登录 ChatGPT 官方账号后使用插件分享与共享目录/),
    ).toBeTruthy();

    fireEvent.click(screen.getByRole("tab", { name: /插件市场/ }));
    fireEvent.click(await screen.findByRole("button", { name: "查看「Sample Plugin」详情" }));
    expect(await screen.findByText("Full plugin description")).toBeTruthy();
    expect(screen.getByRole("button", { name: "分享" })).toBeDisabled();
    expect(
      screen.getByText(/插件分享需要 ChatGPT 官方账号：请到「设置 → 模型」登录后再分享/),
    ).toBeTruthy();
  });

  it("分享页签可更新分享内容并经确认删除分享", async () => {
    shareItems = [
      {
        plugin: {
          ...installed,
          installed_path: "/tmp/market/plugins/sample",
          share_context: {
            remote_plugin_id: "plugins_123",
            remote_version: "1.0.0",
            share_url: "https://chatgpt.example/plugins/share/123",
            discoverability: "UNLISTED",
            can_publish_to_workspace: true,
            share_principals: [
              { principal_type: "user", principal_id: "u1", name: "Alice", role: "editor" },
              { principal_type: "workspace", principal_id: "acc-1", name: "Workspace", role: "reader" },
            ],
          },
        },
        local_plugin_path: "/tmp/market/plugins/sample",
      },
    ];
    renderPage();
    await screen.findByText("Installed Plugin");
    fireEvent.click(screen.getByRole("tab", { name: /分享/ }));

    expect(await screen.findByText("未列出链接")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Installed Plugin" })).toBeNull();
    expect(screen.getByRole("link", { name: "https://chatgpt.example/plugins/share/123" })).toHaveAttribute(
      "href",
      "https://chatgpt.example/plugins/share/123",
    );
    expect(screen.getByText(/Alice（用户 · 可编辑）、Workspace（工作区 · 只读）/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "复制链接" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("复制失败，请长按链接手动复制");

    fireEvent.click(screen.getByRole("button", { name: "更新分享内容" }));
    const updateDialog = await screen.findByRole("dialog");
    expect(within(updateDialog).getByText("更新分享「Installed Plugin」？")).toBeTruthy();
    fireEvent.click(within(updateDialog).getByRole("button", { name: "更新分享" }));
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        "/api/codex/plugins/share/save",
        expect.objectContaining({
          body: JSON.stringify({
            plugin_id: installed.id,
            cwd: "/ws",
            remote_plugin_id: "plugins_123",
            discoverability: "",
            share_targets: [],
          }),
        }),
      );
    });

    expect(await screen.findByText("分享已更新")).toBeTruthy();
    expect(screen.getByText("重开相关对话后生效。")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "删除分享" }));
    const deleteDialog = await screen.findByRole("dialog");
    expect(within(deleteDialog).getByText("删除分享「Installed Plugin」？")).toBeTruthy();
    fireEvent.click(within(deleteDialog).getByRole("button", { name: "删除分享" }));
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        "/api/codex/plugins/share/delete",
        expect.objectContaining({ body: JSON.stringify({ remote_plugin_id: "plugins_123" }) }),
      );
    });
  });

  it("分享权限弹窗预填可编辑对象，只读展示 Codex 管理对象并提交权限", async () => {
    shareItems = [
      {
        plugin: {
          ...installed,
          share_context: {
            remote_plugin_id: "plugins_123",
            discoverability: "UNLISTED",
            can_publish_to_workspace: false,
            share_principals: [
              { principal_type: "user", principal_id: "u1", name: "Alice", role: "editor" },
              { principal_type: "group", principal_id: "g1", name: "Team", role: "reader" },
              { principal_type: "workspace", principal_id: "acc-1", name: "Workspace", role: "reader" },
            ],
          },
        },
      },
    ];
    renderPage();
    await screen.findByText("Installed Plugin");
    fireEvent.click(screen.getByRole("tab", { name: /分享/ }));
    fireEvent.click(await screen.findByRole("button", { name: "编辑可见范围" }));

    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByRole("radio", { name: /未列出链接/ })).toBeChecked();
    expect(within(dialog).getByRole("radio", { name: /列出（LISTED）/ })).toBeDisabled();
    const ids = within(dialog).getAllByLabelText("共享对象 ID") as HTMLInputElement[];
    expect(ids.map((el) => el.value)).toEqual(["u1", "g1"]);
    expect(within(dialog).getByText("由 Codex 自动管理")).toBeTruthy();
    expect(within(dialog).getByText("Workspace · 工作区 · 只读")).toBeTruthy();

    fireEvent.click(within(dialog).getByRole("radio", { name: /私有/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "保存权限" }));
    const confirmTitle = await screen.findByText("更新分享权限「Installed Plugin」？");
    const confirmDialog = confirmTitle.closest("[role='dialog']") as HTMLElement;
    expect(within(confirmDialog).getByText(/可见范围：私有；共享对象：2 个/)).toBeTruthy();
    fireEvent.click(within(confirmDialog).getByRole("button", { name: "保存权限" }));
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        "/api/codex/plugins/share/targets",
        expect.objectContaining({
          body: JSON.stringify({
            remote_plugin_id: "plugins_123",
            discoverability: "PRIVATE",
            share_targets: [
              { principal_type: "user", principal_id: "u1", role: "editor" },
              { principal_type: "group", principal_id: "g1", role: "reader" },
            ],
          }),
        }),
      );
    });
  });

  it("创建分享时共享对象 ID 非法会就地报错", async () => {
    renderPage();
    await screen.findByText("Installed Plugin");
    fireEvent.click(screen.getByRole("tab", { name: /插件市场/ }));
    fireEvent.click(await screen.findByRole("button", { name: "查看「Sample Plugin」详情" }));
    await screen.findByText("Full plugin description");
    fireEvent.click(screen.getByRole("button", { name: "分享" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: /高级：指定共享对象/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /添加共享对象/ }));
    fireEvent.change(within(dialog).getByLabelText("共享对象 ID"), { target: { value: "u 1" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建分享" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("共享对象需要填写主体 ID");
    expect(apiFetch).not.toHaveBeenCalledWith("/api/codex/plugins/share/save", expect.anything());
  });

  it("工作区与共享市场只读展示，共享插件只提供检出", async () => {
    const wsp: CodexPlugin = {
      ...sample,
      id: "wsp@ws-market",
      name: "wsp",
      marketplace_name: "ws-market",
      marketplace_path: "/ws/.agents/plugins/marketplace.json",
      source: { type: "local", path: "/ws/plugins/wsp" },
      interface: { ...sample.interface!, display_name: "Workspace Plugin" },
    };
    const shared: CodexPlugin = {
      ...sample,
      id: "sharedthing@shared-market",
      name: "sharedthing",
      marketplace_name: "shared-market",
      marketplace_path: undefined,
      source: { type: "remote" },
      remote_plugin_id: "plugins_777",
      share_context: {
        remote_plugin_id: "plugins_777",
        discoverability: "UNLISTED",
        share_url: "https://chatgpt.example/plugins/share/777",
      },
      interface: { ...sample.interface!, display_name: "Shared Thing" },
    };
    listData = {
      ...listData,
      marketplaces: [
        {
          name: "ws-market",
          path: "/ws/.agents/plugins/marketplace.json",
          display_name: "Workspace Market",
          origin: "workspace",
          plugins: [wsp],
        },
        {
          name: "shared-market",
          display_name: "Shared Market",
          origin: "shared",
          plugins: [shared],
        },
      ],
      installed: [],
    };
    renderPage();
    expect(await screen.findByText("还没有安装任何插件")).toBeTruthy();
    fireEvent.click(screen.getByRole("tab", { name: /插件市场/ }));
    fireEvent.click(await screen.findByRole("button", { name: "市场来源（2）" }));

    const wsRow = screen.getByText("ws-market").closest("li") as HTMLElement;
    expect(within(wsRow).getByText("工作区")).toBeTruthy();
    expect(within(wsRow).getByText("随工作区发现")).toBeTruthy();
    expect(within(wsRow).queryByRole("button")).toBeNull();

    const sharedRow = screen.getByText("shared-market").closest("li") as HTMLElement;
    expect(within(sharedRow).getByText("共享给我")).toBeTruthy();
    expect(within(sharedRow).getByText("远程共享目录")).toBeTruthy();
    expect(within(sharedRow).queryByRole("button")).toBeNull();

    const sharedItem = screen.getByRole("button", { name: "查看「Shared Thing」详情" }).closest("li") as HTMLElement;
    expect(within(sharedItem).getByRole("button", { name: "检出" })).toBeTruthy();
    expect(within(sharedItem).queryByRole("button", { name: "安装" })).toBeNull();
    fireEvent.click(within(sharedItem).getByRole("button", { name: "检出" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("检出共享插件「Shared Thing」？")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "检出" }));
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        "/api/codex/plugins/share/checkout",
        expect.objectContaining({ body: JSON.stringify({ remote_plugin_id: "plugins_777" }) }),
      );
    });
    expect(screen.getByText(/分享\/检出或切换市场/)).toBeTruthy();
  });

  it("非本地来源插件只有分享上下文时详情页显示更新分享", async () => {
    detailData = {
      ...DETAIL,
      plugin: {
        ...installed,
        source: { type: "git", url: "https://example.com/p.git", ref: "main" },
        share_context: {
          remote_plugin_id: "plugins_123",
          discoverability: "UNLISTED",
        },
      },
      marketplace_name: "probe-market",
      marketplace_path: installed.marketplace_path,
    };
    renderPage();
    await screen.findByText("Installed Plugin");
    fireEvent.click(screen.getByRole("button", { name: "查看「Installed Plugin」详情" }));
    expect(await screen.findByText("Full plugin description")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "更新分享" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("更新插件分享")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "更新分享" }));
    await waitFor(() => {
      expect(apiFetch).toHaveBeenCalledWith(
        "/api/codex/plugins/share/save",
        expect.objectContaining({
          body: JSON.stringify({
            plugin_id: installed.id,
            cwd: "/ws",
            remote_plugin_id: "plugins_123",
            discoverability: "",
            share_targets: [],
          }),
        }),
      );
    });
  });

  it("英文界面下共享对象列表使用英文标点", async () => {
    shareItems = [
      {
        plugin: {
          ...installed,
          share_context: {
            remote_plugin_id: "plugins_123",
            discoverability: "UNLISTED",
            share_principals: [
              { principal_type: "user", principal_id: "u1", name: "Alice", role: "editor" },
              { principal_type: "workspace", principal_id: "acc-1", name: "Workspace", role: "reader" },
            ],
          },
        },
      },
    ];
    renderPage("en");
    await screen.findByText("Installed Plugin");
    fireEvent.click(screen.getByRole("tab", { name: /Shares/ }));
    expect(await screen.findByText(/Alice \(User · Editor\), Workspace \(Workspace · Reader\)/)).toBeTruthy();
  });

  it("详情页显示后台任务启动错误", async () => {
    renderPage();
    await screen.findByText("Installed Plugin");
    fireEvent.click(screen.getByRole("button", { name: "查看「Installed Plugin」详情" }));
    await screen.findByText("Full plugin description");
    fireEvent.click(screen.getByRole("button", { name: "分享" }));
    const dialog = await screen.findByRole("dialog");
    apiFetch.mockImplementationOnce(() => Promise.reject(new Error("网络错误")));
    fireEvent.click(within(dialog).getByRole("button", { name: "创建分享" }));
    expect(await screen.findByText("网络错误")).toBeTruthy();
  });

  it("顶部刷新同时刷新已加载的分享列表", async () => {
    renderPage();
    await screen.findByText("Installed Plugin");
    fireEvent.click(screen.getByRole("tab", { name: /分享/ }));
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/codex/plugins/shares"));
    apiFetch.mockClear();
    fireEvent.click(screen.getByRole("button", { name: "刷新插件" }));
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/codex/plugins?refresh=1&cwd=%2Fws"));
    await waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/api/codex/plugins/shares"));
  });
});
