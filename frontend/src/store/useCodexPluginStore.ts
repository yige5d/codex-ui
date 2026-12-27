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
  normalizeCodexPluginDetail,
  normalizeCodexPlugins,
  normalizeCodexPluginSearch,
} from "../lib/codexPlugins";
import type {
  CodexPluginDetail,
  CodexPluginJob,
  CodexPluginSearchItem,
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
  search: SearchState;
  detail: CodexPluginDetail | null;
  detailTarget: PluginDetailRef | null;
  detailLoading: boolean;
  detailError: string | null;

  load: (refresh?: boolean) => Promise<void>;
  reload: () => Promise<void>;
  install: (pluginName: string, marketplacePath?: string, remoteMarketplaceName?: string) => Promise<boolean>;
  uninstall: (pluginId: string) => Promise<boolean>;
  setEnabled: (pluginId: string, enabled: boolean) => Promise<boolean>;
  marketplaceAdd: (source: string, ref?: string, sparsePaths?: string[]) => Promise<boolean>;
  marketplaceRemove: (name: string) => Promise<boolean>;
  marketplaceUpgrade: (name?: string) => Promise<boolean>;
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
    if (append) set({ search: { ...state.search, loadingMore: true, error: null } });
    else set({ search: { ...state.search, loading: true, loadingMore: false, error: null } });
    try {
      const qs = new URLSearchParams({ q: term, limit: String(SEARCH_LIMIT) });
      if (cursor) qs.set("cursor", cursor);
      const page = normalizeCodexPluginSearch(await apiFetch(`/api/codex/plugins/search?${qs.toString()}`));
      if (seq !== searchSeq) return;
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
      if (seq !== searchSeq) return;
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
    search: EMPTY_SEARCH,
    detail: null,
    detailTarget: null,
    detailLoading: false,
    detailError: null,

    load: async (refresh = false) => {
      const first = !get().loaded;
      set({
        loading: first,
        refreshing: !first && refresh,
        error: null,
      });
      try {
        const data = normalizeCodexPlugins(
          await apiFetch(`/api/codex/plugins${refresh ? "?refresh=1" : ""}`),
        );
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
        set({ error: errText(e), loading: false, refreshing: false });
      }
    },

    reload: async () => {
      await get().load(true);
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
      set({ detailTarget: ref, detail: null, detailLoading: true, detailError: null });
      try {
        const qs = new URLSearchParams({ plugin: ref.pluginName });
        if (ref.marketplacePath) qs.set("marketplace_path", ref.marketplacePath);
        if (ref.remoteMarketplaceName) qs.set("remote_marketplace_name", ref.remoteMarketplaceName);
        const raw = await apiFetch(`/api/codex/plugins/detail?${qs.toString()}`);
        if (seq !== detailSeq) return;
        const detail = normalizeCodexPluginDetail(raw);
        if (!detail) {
          set({ detailLoading: false, detailError: "插件详情响应格式异常" });
          return;
        }
        set({ detail, detailLoading: false });
      } catch (e) {
        if (seq !== detailSeq) return;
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
  useCodexPluginStore.setState({
    data: EMPTY_CODEX_PLUGINS,
    loaded: false,
    loading: false,
    refreshing: false,
    busy: false,
    error: null,
    job: null,
    search: EMPTY_SEARCH,
    detail: null,
    detailTarget: null,
    detailLoading: false,
    detailError: null,
  });
}

function clearPoll(): void {
  if (pollTimer) {
    clearTimeout(pollTimer);
    pollTimer = null;
  }
}
