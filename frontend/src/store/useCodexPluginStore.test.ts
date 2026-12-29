import { beforeEach, describe, expect, it, vi } from "vitest";
import { resetCodexPluginStoreForTest, useCodexPluginStore } from "./useCodexPluginStore";
import type { CodexPluginDetail, CodexPluginsPayload } from "../transport/types";

const apiFetch = vi.fn();
vi.mock("../lib/runtime", () => ({
  apiFetch: (...args: unknown[]) => apiFetch(...args),
}));

const plugin = {
  id: "sample@probe-market",
  name: "sample",
  version: "1.2.0",
  installed: false,
  enabled: false,
  install_policy: "AVAILABLE",
  auth_policy: "ON_INSTALL",
  availability: "AVAILABLE",
  source: { type: "local", path: "/tmp/market/sample" },
  keywords: [],
  marketplace_name: "probe-market",
  marketplace_path: "/tmp/market/.agents/plugins/marketplace.json",
};

const PAYLOAD: CodexPluginsPayload = {
  marketplaces: [{ name: "probe-market", path: plugin.marketplace_path, display_name: "Probe", plugins: [plugin] }],
  installed: [],
  marketplace_load_errors: [],
  featured_plugin_ids: [],
  job: null,
};

const DETAIL: CodexPluginDetail = {
  marketplace_name: "probe-market",
  marketplace_path: plugin.marketplace_path,
  plugin,
  description: "detail",
  skills: [],
  hooks: [],
  apps: [],
  mcp_servers: [],
  scheduled_tasks: [],
};

beforeEach(() => {
  resetCodexPluginStoreForTest();
  apiFetch.mockReset();
});

describe("useCodexPluginStore", () => {
  it("load 支持普通与强制刷新，并归一化 job", async () => {
    apiFetch.mockResolvedValueOnce({
      ...PAYLOAD,
      job: { id: "j1", kind: "install", phase: "done", message: "ok", started_at: "2026-01-01T00:00:00Z" },
    });
    await useCodexPluginStore.getState().load(false);
    expect(apiFetch).toHaveBeenCalledWith("/api/codex/plugins");
    expect(useCodexPluginStore.getState().loaded).toBe(true);
    expect(useCodexPluginStore.getState().job?.phase).toBe("done");
    expect(useCodexPluginStore.getState().data.marketplaces[0].plugins[0].keywords).toEqual([]);

    apiFetch.mockResolvedValueOnce(PAYLOAD);
    await useCodexPluginStore.getState().reload();
    expect(apiFetch).toHaveBeenLastCalledWith("/api/codex/plugins?refresh=1");
  });

  it("load 失败写 error 且不标记 loaded", async () => {
    apiFetch.mockRejectedValueOnce(new Error("当前 Codex 版本不支持插件管理"));
    await useCodexPluginStore.getState().load(false);
    expect(useCodexPluginStore.getState().loaded).toBe(false);
    expect(useCodexPluginStore.getState().error).toContain("不支持插件管理");
    expect(useCodexPluginStore.getState().loading).toBe(false);
  });

  it("install 启动任务、轮询 job、结束后刷新列表", async () => {
    apiFetch.mockImplementation((path: string) => {
      if (path === "/api/codex/plugins/install") {
        return Promise.resolve({
          job: { id: "j1", kind: "install", phase: "running", target: "sample", started_at: "2026-01-01T00:00:00Z" },
        });
      }
      if (path === "/api/codex/plugins/job") {
        return Promise.resolve({
          job: {
            id: "j1",
            kind: "install",
            phase: "done",
            message: "插件已安装",
            apps_needing_auth: [{ id: "a", name: "App" }],
            started_at: "2026-01-01T00:00:00Z",
          },
        });
      }
      if (path === "/api/codex/plugins") {
        return Promise.resolve({
          ...PAYLOAD,
          job: {
            id: "j1",
            kind: "install",
            phase: "done",
            message: "插件已安装",
            apps_needing_auth: [{ id: "a", name: "App" }],
            started_at: "2026-01-01T00:00:00Z",
          },
        });
      }
      return Promise.resolve({});
    });
    const ok = await useCodexPluginStore
      .getState()
      .install("sample", plugin.marketplace_path, undefined);
    expect(ok).toBe(true);
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/install",
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({
          plugin_name: "sample",
          marketplace_path: plugin.marketplace_path,
          remote_marketplace_name: "",
        }),
      }),
    );
    expect(apiFetch).toHaveBeenCalledWith("/api/codex/plugins/job");
    expect(useCodexPluginStore.getState().job?.message).toBe("插件已安装");
    expect(useCodexPluginStore.getState().busy).toBe(false);
    expect(useCodexPluginStore.getState().loaded).toBe(true);
  });

  it("enabled/uninstall/marketplace 写入对应请求体", async () => {
    apiFetch.mockImplementation((path: string) => {
      if (path === "/api/codex/plugins/job") {
        return Promise.resolve({
          job: { id: "j", kind: "x", phase: "done", started_at: "2026-01-01T00:00:00Z" },
        });
      }
      if (path === "/api/codex/plugins") return Promise.resolve(PAYLOAD);
      return Promise.resolve({ job: { id: "j", kind: "x", phase: "running", started_at: "2026-01-01T00:00:00Z" } });
    });
    await useCodexPluginStore.getState().setEnabled(plugin.id, false);
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/enabled",
      expect.objectContaining({ body: JSON.stringify({ plugin_id: plugin.id, enabled: false }) }),
    );
    await useCodexPluginStore.getState().uninstall(plugin.id);
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/uninstall",
      expect.objectContaining({ body: JSON.stringify({ plugin_id: plugin.id }) }),
    );
    await useCodexPluginStore.getState().marketplaceAdd("/tmp/m", "main", ["plugins/a"]);
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/marketplace",
      expect.objectContaining({
        body: JSON.stringify({ action: "add", source: "/tmp/m", ref: "main", sparse_paths: ["plugins/a"] }),
      }),
    );
    await useCodexPluginStore.getState().marketplaceRemove("m");
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/marketplace",
      expect.objectContaining({ body: JSON.stringify({ action: "remove", name: "m" }) }),
    );
    await useCodexPluginStore.getState().marketplaceUpgrade("m");
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/marketplace",
      expect.objectContaining({ body: JSON.stringify({ action: "upgrade", name: "m" }) }),
    );
  });

  it("搜索防抖后发请求并支持游标追加", async () => {
    const page1 = { items: [{ plugin, marketplace_name: "probe-market", marketplace_path: plugin.marketplace_path }], next_cursor: "c2" };
    const page2 = { items: [{ plugin: { ...plugin, id: "two@probe-market", name: "two" }, marketplace_name: "probe-market" }] };
    apiFetch.mockImplementation((path: string) => {
      if (path.includes("cursor=c2")) return Promise.resolve(page2);
      return Promise.resolve(page1);
    });
    useCodexPluginStore.getState().setSearchQuery("sam");
    expect(useCodexPluginStore.getState().search.loading).toBe(true);
    await new Promise((r) => setTimeout(r, 300));
    expect(apiFetch).toHaveBeenCalledWith(expect.stringMatching(/^\/api\/codex\/plugins\/search\?q=sam&limit=20$/));
    expect(useCodexPluginStore.getState().search.items).toHaveLength(1);
    expect(useCodexPluginStore.getState().search.cursor).toBe("c2");

    await useCodexPluginStore.getState().loadMoreSearch();
    expect(apiFetch).toHaveBeenLastCalledWith(expect.stringContaining("cursor=c2"));
    expect(useCodexPluginStore.getState().search.items.map((i) => i.plugin.name)).toEqual(["sample", "two"]);
    // 清空查询立即复位，不发请求
    apiFetch.mockClear();
    useCodexPluginStore.getState().setSearchQuery("   ");
    expect(useCodexPluginStore.getState().search.items).toEqual([]);
    expect(apiFetch).not.toHaveBeenCalled();
  });

  it("openDetail 带上市场来源，closeDetail 清空状态", async () => {
    apiFetch.mockResolvedValueOnce(DETAIL);
    await useCodexPluginStore.getState().openDetail({
      pluginName: "sample",
      marketplacePath: plugin.marketplace_path,
    });
    expect(apiFetch).toHaveBeenCalledWith(
      expect.stringContaining("/api/codex/plugins/detail?"),
    );
    expect(apiFetch.mock.calls[0][0]).toContain("plugin=sample");
    expect(useCodexPluginStore.getState().detail?.plugin.id).toBe(plugin.id);
    useCodexPluginStore.getState().closeDetail();
    expect(useCodexPluginStore.getState().detail).toBeNull();
    expect(useCodexPluginStore.getState().detailTarget).toBeNull();
  });

  it("setCwd 重置工作区相关状态，load 与搜索带上 cwd", async () => {
    apiFetch.mockImplementation((path: string) => {
      if (path.startsWith("/api/codex/plugins/search")) return Promise.resolve({ items: [] });
      return Promise.resolve(PAYLOAD);
    });
    const store = useCodexPluginStore.getState();
    store.setCwd("/ws");
    await useCodexPluginStore.getState().load(false);
    expect(apiFetch).toHaveBeenLastCalledWith("/api/codex/plugins?cwd=%2Fws");
    expect(useCodexPluginStore.getState().loaded).toBe(true);

    useCodexPluginStore.setState({
      shares: [{ plugin }],
      sharesLoaded: true,
      appStatus: { a: { id: "a", name: "A", accessible: true } },
    });
    useCodexPluginStore.getState().setCwd("/ws");
    expect(useCodexPluginStore.getState().loaded).toBe(true);
    expect(useCodexPluginStore.getState().shares).toHaveLength(1);

    useCodexPluginStore.getState().setCwd("/other");
    expect(useCodexPluginStore.getState().loaded).toBe(false);
    expect(useCodexPluginStore.getState().shares).toEqual([]);
    expect(useCodexPluginStore.getState().sharesLoaded).toBe(false);
    expect(useCodexPluginStore.getState().appStatus).toEqual({});

    useCodexPluginStore.getState().setSearchQuery("sam");
    await new Promise((r) => setTimeout(r, 300));
    expect(apiFetch).toHaveBeenLastCalledWith(
      expect.stringMatching(/^\/api\/codex\/plugins\/search\?q=sam&limit=20&cwd=%2Fother$/),
    );
  });

  it("loadShares 与 loadApps 归一化并记录 auth_required/错误", async () => {
    apiFetch.mockResolvedValueOnce({
      auth_required: true,
      items: [{ plugin: { ...plugin, share_context: { remote_plugin_id: "p1", share_url: "https://x.test/p1" } } }],
    });
    await useCodexPluginStore.getState().loadShares();
    expect(useCodexPluginStore.getState().sharesLoaded).toBe(true);
    expect(useCodexPluginStore.getState().sharesAuthRequired).toBe(true);
    expect(useCodexPluginStore.getState().shares[0].plugin.share_context?.remote_plugin_id).toBe("p1");

    apiFetch.mockResolvedValueOnce({
      apps: [
        { id: "app-1", name: "App", accessible: false },
        { id: "app-2", name: "App 2", accessible: true },
      ],
    });
    const res = await useCodexPluginStore.getState().loadApps(["app-1", "app-2"], true);
    expect(apiFetch).toHaveBeenLastCalledWith("/api/codex/plugins/apps?ids=app-1%2Capp-2&refresh=1");
    expect(res?.apps).toHaveLength(2);
    expect(useCodexPluginStore.getState().appStatus["app-1"].accessible).toBe(false);
    expect(useCodexPluginStore.getState().appsAuthRequired).toBe(false);

    apiFetch.mockResolvedValueOnce({ auth_required: true, apps: [] });
    await useCodexPluginStore.getState().loadApps(["app-1"], false);
    expect(useCodexPluginStore.getState().appsAuthRequired).toBe(true);

    apiFetch.mockRejectedValueOnce(new Error("app list failed"));
    expect(await useCodexPluginStore.getState().loadApps(["app-1"])).toBeNull();
    expect(useCodexPluginStore.getState().appsError).toContain("app list failed");
  });

  it("切换工作区后丢弃旧工作区的迟到列表/分享/应用/详情/搜索响应", async () => {
    let resolveListA!: (v: unknown) => void;
    let resolveSharesA!: (v: unknown) => void;
    let resolveAppsA!: (v: unknown) => void;
    let resolveDetailA!: (v: unknown) => void;
    let resolveSearchA!: (v: unknown) => void;
    const payloadFor = (name: string): CodexPluginsPayload => ({
      ...PAYLOAD,
      marketplaces: [{ name, plugins: [{ ...plugin, marketplace_name: name }] }],
    });
    apiFetch.mockImplementation((path: string) => {
      if (path === "/api/codex/plugins?cwd=%2FA") return new Promise((r) => (resolveListA = r));
      if (path === "/api/codex/plugins?cwd=%2FB") return Promise.resolve(payloadFor("B"));
      if (path === "/api/codex/plugins/shares") return new Promise((r) => (resolveSharesA = r));
      if (path.startsWith("/api/codex/plugins/apps")) return new Promise((r) => (resolveAppsA = r));
      if (path.startsWith("/api/codex/plugins/detail")) return new Promise((r) => (resolveDetailA = r));
      if (path.startsWith("/api/codex/plugins/search")) return new Promise((r) => (resolveSearchA = r));
      return Promise.resolve({});
    });
    const store = useCodexPluginStore.getState();
    store.setCwd("/A");
    const listA = store.load(false);
    const sharesA = store.loadShares();
    const appsA = store.loadApps(["app-1"]);
    const detailA = store.openDetail({ pluginName: "sample" });
    store.setSearchQuery("sam");
    await new Promise((r) => setTimeout(r, 300));

    useCodexPluginStore.getState().setCwd("/B");
    await useCodexPluginStore.getState().load(false);
    expect(useCodexPluginStore.getState().data.marketplaces[0].name).toBe("B");

    resolveListA(payloadFor("A"));
    resolveSharesA({ items: [{ plugin }] });
    resolveAppsA({ apps: [{ id: "app-1", name: "App", accessible: false }] });
    resolveDetailA(DETAIL);
    resolveSearchA({ items: [{ plugin, marketplace_name: "A" }] });
    await Promise.all([listA, sharesA, appsA, detailA]);
    await new Promise((r) => setTimeout(r, 0));

    const state = useCodexPluginStore.getState();
    expect(state.cwd).toBe("/B");
    expect(state.data.marketplaces[0].name).toBe("B");
    expect(state.shares).toEqual([]);
    expect(state.sharesLoaded).toBe(false);
    expect(state.appStatus).toEqual({});
    expect(state.detail).toBeNull();
    expect(state.search.items).toEqual([]);
    expect(state.search.loading).toBe(false);
  });

  it("分享写操作发送对应请求体，完成后刷新列表与已加载的分享", async () => {
    apiFetch.mockImplementation((path: string) => {
      if (path === "/api/codex/plugins/job") {
        return Promise.resolve({
          job: { id: "j", kind: "share-save", phase: "done", message: "ok", started_at: "2026-01-01T00:00:00Z" },
        });
      }
      if (path === "/api/codex/plugins") return Promise.resolve(PAYLOAD);
      if (path.startsWith("/api/codex/plugins/shares")) return Promise.resolve({ items: [] });
      return Promise.resolve({ job: { id: "j", kind: "share-save", phase: "running", started_at: "2026-01-01T00:00:00Z" } });
    });
    useCodexPluginStore.setState({ sharesLoaded: true, cwd: "/ws" });

    const opts = {
      discoverability: "UNLISTED",
      shareTargets: [{ principal_type: "user" as const, principal_id: "u1", role: "editor" as const }],
    };
    expect(await useCodexPluginStore.getState().shareSave(plugin.id, opts)).toBe(true);
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/share/save",
      expect.objectContaining({
        body: JSON.stringify({
          plugin_id: plugin.id,
          cwd: "/ws",
          remote_plugin_id: "",
          discoverability: "UNLISTED",
          share_targets: [{ principal_type: "user", principal_id: "u1", role: "editor" }],
        }),
      }),
    );
    expect(apiFetch).toHaveBeenCalledWith("/api/codex/plugins/shares");

    await useCodexPluginStore.getState().updateShareTargets("p1", "LISTED", []);
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/share/targets",
      expect.objectContaining({
        body: JSON.stringify({ remote_plugin_id: "p1", discoverability: "LISTED", share_targets: [] }),
      }),
    );
    await useCodexPluginStore.getState().checkoutShare("p1");
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/share/checkout",
      expect.objectContaining({ body: JSON.stringify({ remote_plugin_id: "p1" }) }),
    );
    await useCodexPluginStore.getState().deleteShare("p1");
    expect(apiFetch).toHaveBeenCalledWith(
      "/api/codex/plugins/share/delete",
      expect.objectContaining({ body: JSON.stringify({ remote_plugin_id: "p1" }) }),
    );
  });

  it("loadApps 同一工作区连续请求只保留最后一次响应", async () => {
    let resolveFirst!: (v: unknown) => void;
    let resolveSecond!: (v: unknown) => void;
    apiFetch.mockImplementation((path: string) => {
      if (path.includes("ids=app-1")) return new Promise((r) => (resolveFirst = r));
      if (path.includes("ids=app-2")) return new Promise((r) => (resolveSecond = r));
      return Promise.resolve({});
    });
    const first = useCodexPluginStore.getState().loadApps(["app-1"]);
    const second = useCodexPluginStore.getState().loadApps(["app-2"]);
    resolveSecond({ apps: [{ id: "app-2", name: "App 2", accessible: true }] });
    await second;
    resolveFirst({ apps: [{ id: "app-1", name: "App 1", accessible: false }] });
    expect(await first).toBeNull();
    const state = useCodexPluginStore.getState();
    expect(state.appStatus["app-2"]?.accessible).toBe(true);
    expect(state.appStatus["app-1"]).toBeUndefined();
    expect(state.appsLoading).toBe(false);
  });
});
