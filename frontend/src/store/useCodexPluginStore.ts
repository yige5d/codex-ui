// Codex 原生插件页的数据层：/api/codex/plugins* 的读写与后台任务轮询。
//
// 与旧 Claude 插件 store 的关键区别：
//   - 列表与已安装合成一次读取（后端并发查 plugin/list + plugin/installed）；
//   - 写操作是单槽后台任务，发完请求后轮询 /api/codex/plugins/job，结束才刷新列表；
//   - 搜索直接走 Codex 的 plugin/search（游标分页），不在前端缓存目录；
//   - 插件启停失败不伪造成功：后端写 config.toml 后还会重新读列表确认。

import { create } from "zustand";
import { apiFetch } from "../lib/runtime";
import { errText } from "../lib/errors";
import {
  EMPTY_CODEX_PLUGINS,
  normalizeCodexPluginApps,
  normalizeCodexPluginDetail,
  normalizeCodexPlugins,
  normalizeCodexPluginSearch,
  normalizeCodexPluginShares,
} from "../lib/codexPlugins";
import type {
  CodexPluginAppStatus,
  CodexPluginAppsPayload,
  CodexPluginDetail,
  CodexPluginJob,
  CodexPluginSearchItem,
  CodexPluginShareItem,
  CodexPluginShareTargetInput,
  CodexPluginsPayload,
} from "../transport/types";

const POLL_MS = 1000;
const QUERY_DEBOUNCE_MS = 250;
const SEARCH_LIMIT = 20;

export interface PluginDetailRef {
  pluginName: string;
  marketplacePath?: string;
  remoteMarketplaceName?: string;
}

interface SearchState {
  query: string;
  items: CodexPluginSearchItem[];
  loading: boolean;
  loadingMore: boolean;
  cursor: string;
  error: string | null;
}

interface CodexPluginState {
  data: CodexPluginsPayload;
  loaded: boolean;
  loading: boolean;
  refreshing: boolean;
  busy: boolean;
  error: string | null;
  job: CodexPluginJob | null;
  cwd: string;
  search: SearchState;
  detail: CodexPluginDetail | null;
  detailTarget: PluginDetailRef | null;
  detailLoading: boolean;
  detailError: string | null;
  shares: CodexPluginShareItem[];
  sharesLoaded: boolean;
  sharesLoading: boolean;
  sharesAuthRequired: boolean;
  sharesError: string | null;
  appStatus: Record<string, CodexPluginAppStatus>;
  appsLoading: boolean;
  appsAuthRequired: boolean;
  appsError: string | null;

  setCwd: (cwd: string) => void;
  load: (refresh?: boolean) => Promise<void>;
  reload: () => Promise<void>;
  loadShares: () => Promise<void>;
  loadApps: (ids?: string[], refresh?: boolean) => Promise<CodexPluginAppsPayload | null>;
  install: (pluginName: string, marketplacePath?: string, remoteMarketplaceName?: string) => Promise<boolean>;
  uninstall: (pluginId: string) => Promise<boolean>;
  setEnabled: (pluginId: string, enabled: boolean) => Promise<boolean>;
  marketplaceAdd: (source: string, ref?: string, sparsePaths?: string[]) => Promise<boolean>;
  marketplaceRemove: (name: string) => Promise<boolean>;
  marketplaceUpgrade: (name?: string) => Promise<boolean>;
  shareSave: (
    pluginId: string,
    opts?: {
      cwd?: string;
      remotePluginId?: string;
      discoverability?: string;
      shareTargets?: CodexPluginShareTargetInput[];
    },
  ) => Promise<boolean>;
  updateShareTargets: (
    remotePluginId: string,
    discoverability: string,
    shareTargets: CodexPluginShareTargetInput[],
  ) => Promise<boolean>;
  checkoutShare: (remotePluginId: string) => Promise<boolean>;
  deleteShare: (remotePluginId: string) => Promise<boolean>;
  setSearchQuery: (query: string) => void;
  loadMoreSearch: () => Promise<void>;
  openDetail: (ref: PluginDetailRef) => Promise<void>;
  closeDetail: () => void;
  setError: (msg: string | null) => void;
}

let pollTimer: ReturnType<typeof setTimeout> | null = null;
let searchTimer: ReturnType<typeof setTimeout> | null = null;
let searchSeq = 0;
let detailSeq = 0;
let appsSeq = 0;
let cwdEpoch = 0;

const EMPTY_SEARCH: SearchState = {
  query: "",
  items: [],
  loading: false,
  loadingMore: false,
  cursor: "",
  error: null,
};

export const useCodexPluginStore = create<CodexPluginState>((set, get) => {
  const clearPoll = () => {
    if (pollTimer) {
      clearTimeout(pollTimer);
      pollTimer = null;
    }
  };

  const pollJob = async () => {
    try {
      const res = await apiFetch<{ job: CodexPluginJob | null }>("/api/codex/plugins/job");
      const job = res.job ?? null;
      set({ job });
      if (job?.phase === "running") {
        clearPoll();
        pollTimer = setTimeout(() => {
          pollTimer = null;
          void pollJob();
        }, POLL_MS);
        return;
      }
      clearPoll();
      set({ busy: false });
      await get().load(false);
      if (get().sharesLoaded) await get().loadShares();
      const target = get().detailTarget;
      if (target) await get().openDetail(target);
    } catch (e) {
      clearPoll();
      set({ error: errText(e), busy: false });
    }
  };

  const startJob = async (path: string, body: unknown): Promise<boolean> => {
    clearPoll();
    set({ busy: true, error: null });
    try {
      const res = await apiFetch<{ job: CodexPluginJob }>(path, {
        method: "POST",
        body: JSON.stringify(body),
      });
      set({ job: res.job ?? null });
      await pollJob();
      return true;
    } catch (e) {
      set({ error: errText(e), busy: false });
      return false;
    }
  };

  const runSearch = async (term: string, append: boolean) => {
    const state = get();
    const cursor = append ? state.search.cursor : "";
    const seq = append ? searchSeq : ++searchSeq;
    const epoch = cwdEpoch;
    if (append) set({ search: { ...state.search, loadingMore: true, error: null } });
    else set({ search: { ...state.search, loading: true, loadingMore: false, error: null } });
    try {
      const qs = new URLSearchParams({ q: term, limit: String(SEARCH_LIMIT) });
      if (cursor) qs.set("cursor", cursor);
      const cwd = get().cwd;
      if (cwd) qs.set("cwd", cwd);
      const page = normalizeCodexPluginSearch(await apiFetch(`/api/codex/plugins/search?${qs.toString()}`));
      if (seq !== searchSeq || epoch !== cwdEpoch) return;
      const cur = get().search;
      set({
        search: {
          ...cur,
          items: append ? [...cur.items, ...page.items] : page.items,
          cursor: page.next_cursor ?? "",
          loading: false,
          loadingMore: false,
          error: null,
        },
      });
    } catch (e) {
      if (seq !== searchSeq || epoch !== cwdEpoch) return;
      set({ search: { ...get().search, loading: false, loadingMore: false, error: errText(e) } });
    }
  };

  return {
    data: EMPTY_CODEX_PLUGINS,
    loaded: false,
    loading: false,
    refreshing: false,
    busy: false,
    error: null,
    job: null,
    cwd: "",
    search: EMPTY_SEARCH,
    detail: null,
    detailTarget: null,
    detailLoading: false,
    detailError: null,
    shares: [],
    sharesLoaded: false,
    sharesLoading: false,
    sharesAuthRequired: false,
    sharesError: null,
    appStatus: {},
    appsLoading: false,
    appsAuthRequired: false,
    appsError: null,

    setCwd: (cwd) => {
      const next = cwd.trim();
      if (get().cwd === next) return;
      cwdEpoch++;
      searchSeq++;
      detailSeq++;
      appsSeq++;
      if (searchTimer) {
        clearTimeout(searchTimer);
        searchTimer = null;
      }
      set({
        cwd: next,
        loaded: false,
        data: EMPTY_CODEX_PLUGINS,
        loading: false,
        refreshing: false,
        error: null,
        search: EMPTY_SEARCH,
        detail: null,
        detailTarget: null,
        detailLoading: false,
        detailError: null,
        shares: [],
        sharesLoaded: false,
        sharesLoading: false,
        sharesAuthRequired: false,
        sharesError: null,
        appStatus: {},
        appsLoading: false,
        appsAuthRequired: false,
        appsError: null,
      });
    },

    load: async (refresh = false) => {
      const epoch = cwdEpoch;
      const first = !get().loaded;
      set({
        loading: first,
        refreshing: !first && refresh,
        error: null,
      });
      try {
        const qs = new URLSearchParams();
        if (refresh) qs.set("refresh", "1");
        const cwd = get().cwd;
        if (cwd) qs.set("cwd", cwd);
        const url = qs.toString() ? `/api/codex/plugins?${qs.toString()}` : "/api/codex/plugins";
        const data = normalizeCodexPlugins(await apiFetch(url));
        if (epoch !== cwdEpoch) return;
        set({
          data,
          loaded: true,
          loading: false,
          refreshing: false,
          job: data.job ?? null,
        });
        if (data.job?.phase === "running") {
          set({ busy: true });
          if (!pollTimer) {
            pollTimer = setTimeout(() => {
              pollTimer = null;
              void pollJob();
            }, POLL_MS);
          }
        }
      } catch (e) {
        if (epoch !== cwdEpoch) return;
        set({ error: errText(e), loading: false, refreshing: false });
      }
    },

    reload: async () => {
      await get().load(true);
      if (get().sharesLoaded) await get().loadShares();
    },

    loadShares: async () => {
      const epoch = cwdEpoch;
      set({ sharesLoading: true, sharesError: null });
      try {
        const payload = normalizeCodexPluginShares(await apiFetch("/api/codex/plugins/shares"));
        if (epoch !== cwdEpoch) return;
        set({
          shares: payload.items || [],
          sharesLoaded: true,
          sharesLoading: false,
          sharesAuthRequired: Boolean(payload.auth_required),
          sharesError: null,
        });
      } catch (e) {
        if (epoch !== cwdEpoch) return;
        set({ sharesLoading: false, sharesLoaded: true, sharesError: errText(e) });
      }
    },

    loadApps: async (ids, refresh = false) => {
      const epoch = cwdEpoch;
      const seq = ++appsSeq;
      const qs = new URLSearchParams();
      if (ids && ids.length > 0) qs.set("ids", ids.join(","));
      if (refresh) qs.set("refresh", "1");
      set({ appsLoading: true, appsError: null });
      try {
        const url = qs.toString() ? `/api/codex/plugins/apps?${qs.toString()}` : "/api/codex/plugins/apps";
        const payload = normalizeCodexPluginApps(await apiFetch(url));
        if (seq !== appsSeq || epoch !== cwdEpoch) return null;
        set((state) => {
          const next = { ...state.appStatus };
          for (const app of payload.apps || []) next[app.id] = app;
          return {
            appStatus: next,
            appsLoading: false,
            appsAuthRequired: Boolean(payload.auth_required),
            appsError: null,
          };
        });
        return payload;
      } catch (e) {
        if (seq !== appsSeq || epoch !== cwdEpoch) return null;
        set({ appsLoading: false, appsError: errText(e) });
        return null;
      }
    },

    install: async (pluginName, marketplacePath, remoteMarketplaceName) =>
      startJob("/api/codex/plugins/install", {
        plugin_name: pluginName,
        marketplace_path: marketplacePath ?? "",
        remote_marketplace_name: remoteMarketplaceName ?? "",
      }),

    uninstall: async (pluginId) =>
      startJob("/api/codex/plugins/uninstall", { plugin_id: pluginId }),

    setEnabled: async (pluginId, enabled) =>
      startJob("/api/codex/plugins/enabled", { plugin_id: pluginId, enabled }),

    marketplaceAdd: async (source, ref, sparsePaths) =>
      startJob("/api/codex/plugins/marketplace", {
        action: "add",
        source,
        ref: ref ?? "",
        sparse_paths: sparsePaths ?? [],
      }),

    marketplaceRemove: async (name) =>
      startJob("/api/codex/plugins/marketplace", { action: "remove", name }),

    marketplaceUpgrade: async (name) =>
      startJob("/api/codex/plugins/marketplace", { action: "upgrade", name: name ?? "" }),

    shareSave: async (pluginId, opts) =>
      startJob("/api/codex/plugins/share/save", {
        plugin_id: pluginId,
        cwd: opts?.cwd ?? get().cwd,
        remote_plugin_id: opts?.remotePluginId ?? "",
        discoverability: opts?.discoverability ?? "",
        share_targets: opts?.shareTargets ?? [],
      }),

    updateShareTargets: async (remotePluginId, discoverability, shareTargets) =>
      startJob("/api/codex/plugins/share/targets", {
        remote_plugin_id: remotePluginId,
        discoverability,
        share_targets: shareTargets,
      }),

    checkoutShare: async (remotePluginId) =>
      startJob("/api/codex/plugins/share/checkout", { remote_plugin_id: remotePluginId }),

    deleteShare: async (remotePluginId) =>
      startJob("/api/codex/plugins/share/delete", { remote_plugin_id: remotePluginId }),

    setSearchQuery: (query) => {
      set({ search: { ...get().search, query, error: null } });
      if (searchTimer) {
        clearTimeout(searchTimer);
        searchTimer = null;
      }
      const term = query.trim();
      if (!term) {
        searchSeq++;
        set({ search: { ...get().search, query, items: [], cursor: "", loading: false, loadingMore: false, error: null } });
        return;
      }
      searchSeq++;
      set({ search: { ...get().search, query, items: [], cursor: "", loading: true, loadingMore: false, error: null } });
      searchTimer = setTimeout(() => {
        searchTimer = null;
        void runSearch(term, false);
      }, QUERY_DEBOUNCE_MS);
    },

    loadMoreSearch: async () => {
      const s = get().search;
      if (!s.cursor || s.loading || s.loadingMore) return;
      await runSearch(s.query.trim(), true);
    },

    openDetail: async (ref) => {
      const seq = ++detailSeq;
      const epoch = cwdEpoch;
      set({
        detailTarget: ref,
        detail: null,
        detailLoading: true,
        detailError: null,
        appsAuthRequired: false,
        appsError: null,
      });
      try {
        const qs = new URLSearchParams({ plugin: ref.pluginName });
        if (ref.marketplacePath) qs.set("marketplace_path", ref.marketplacePath);
        if (ref.remoteMarketplaceName) qs.set("remote_marketplace_name", ref.remoteMarketplaceName);
        const raw = await apiFetch(`/api/codex/plugins/detail?${qs.toString()}`);
        if (seq !== detailSeq || epoch !== cwdEpoch) return;
        const detail = normalizeCodexPluginDetail(raw);
        if (!detail) {
          set({ detailLoading: false, detailError: "插件详情响应格式异常" });
          return;
        }
        set({ detail, detailLoading: false });
        const appIds = detail.apps.map((a) => a.id).filter(Boolean);
        if (appIds.length > 0) void get().loadApps(appIds, false);
      } catch (e) {
        if (seq !== detailSeq || epoch !== cwdEpoch) return;
        set({ detailLoading: false, detailError: errText(e) });
      }
    },

    closeDetail: () => {
      detailSeq++;
      set({ detail: null, detailTarget: null, detailLoading: false, detailError: null });
    },

    setError: (msg) => set({ error: msg }),
  };
});

/** 测试用：清掉模块级定时器与序号。 */
export function resetCodexPluginStoreForTest(): void {
  clearPoll();
  if (searchTimer) {
    clearTimeout(searchTimer);
    searchTimer = null;
  }
  searchSeq = 0;
  detailSeq = 0;
  cwdEpoch = 0;
  useCodexPluginStore.setState({
    data: EMPTY_CODEX_PLUGINS,
    loaded: false,
    loading: false,
    refreshing: false,
    busy: false,
    error: null,
    job: null,
    cwd: "",
    search: EMPTY_SEARCH,
    detail: null,
    detailTarget: null,
    detailLoading: false,
    detailError: null,
    shares: [],
    sharesLoaded: false,
    sharesLoading: false,
    sharesAuthRequired: false,
    sharesError: null,
    appStatus: {},
    appsLoading: false,
    appsAuthRequired: false,
    appsError: null,
  });
}

function clearPoll(): void {
  if (pollTimer) {
    clearTimeout(pollTimer);
    pollTimer = null;
  }
}
