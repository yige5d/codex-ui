// 已添加 MCP 服务的运行状态与 OAuth 授权入口。
//
// 自定义远程 MCP 和官方连接器走的是同一条后端链路（`/api/mcp/auth` →
// `mcp_authenticate` → `codex mcp login --no-browser`），只是这里没有固定连接器清单：
// 任何 http/sse 类型的用户级 / 项目级服务都可能返回 needs-auth。此前只有官方连接器
// 卡片给了授权按钮，自定义服务在「已添加 MCP」里只能看到配置，不知道是否已授权，
// 也没法从界面发起授权。
//
// 状态从会话拿（`mcp_status`），只有打开着一条对话时才有权威答案；没有活跃对话时
// 明确提示先打开对话，而不是摆一个点了必然失败的按钮。

import { useEffect, useState } from "react";
import { useT } from "../../lib/i18n";
import { mcpCallbackUrl, navigateAuthWindow, reserveAuthWindow } from "../../lib/mcpAuth";
import { runtimeBase } from "../../lib/runtime";
import { useMcpStore } from "../../store/useMcpStore";
import type { McpServer } from "../../transport/types";
import { Button } from "../common/Button";

const inputClass =
  "w-full rounded-lg border border-line-strong bg-canvas px-2.5 py-1.5 text-[12.5px] text-ink outline-none placeholder:text-faint focus-visible:border-brand/60";

export function McpServerAuth({ srv, activeId }: { srv: McpServer; activeId: string | null }) {
  const t = useT();
  const runtime = useMcpStore((s) => s.runtime);
  const authing = useMcpStore((s) => s.authing);
  const loadRuntime = useMcpStore((s) => s.loadRuntime);
  const startAuth = useMcpStore((s) => s.startAuth);
  const submitAuth = useMcpStore((s) => s.submitAuth);
  const cancelAuthRequest = useMcpStore((s) => s.cancelAuth);
  const logout = useMcpStore((s) => s.logout);
  const setError = useMcpStore((s) => s.setError);

  const [manualAuthUrl, setManualAuthUrl] = useState("");
  const [pasteOpen, setPasteOpen] = useState(false);
  const [pasteValue, setPasteValue] = useState("");
  const [submittingAuth, setSubmittingAuth] = useState(false);
  const [authError, setAuthError] = useState("");
  const [authNotice, setAuthNotice] = useState("");

  // 切换对话 / 页面重新聚焦时状态可能已变（别的设备完成授权、重开会话等）。
  useEffect(() => {
    if (!activeId) return;
    const refresh = () => void loadRuntime(activeId);
    const onVis = () => {
      if (document.visibilityState === "visible") refresh();
    };
    window.addEventListener("focus", refresh);
    document.addEventListener("visibilitychange", onVis);
    return () => {
      window.removeEventListener("focus", refresh);
      document.removeEventListener("visibilitychange", onVis);
    };
  }, [activeId, loadRuntime]);

  if (srv.type !== "http" && srv.type !== "sse") return null;

  const rt = runtime[srv.name];
  const connected = rt?.status === "connected";
  const needsAuth = rt?.status === "needs-auth";
  const failed = rt?.status === "failed";
  const pending = rt?.status === "pending";

  const fail = (msg: string) => {
    setAuthError(msg);
    setError(msg);
  };

  const startAuthFlow = () => {
    setManualAuthUrl("");
    setAuthError("");
    setAuthNotice("");
    setPasteOpen(false);
    setPasteValue("");
    setError(null);
    if (!activeId) {
      fail(t("先打开一条对话，授权请求要发给那个 Codex 进程", "Open a conversation first — authorization runs inside that Codex process"));
      return;
    }
    const win = reserveAuthWindow();
    void (async () => {
      const res = await startAuth(activeId, srv.scope, srv.name, mcpCallbackUrl(runtimeBase()));
      if (!res) {
        setAuthError(useMcpStore.getState().error ?? "");
        win?.close();
        return;
      }
      setPasteOpen(true);
      setPasteValue("");
      if (win && !win.closed && navigateAuthWindow(win, res.auth_url)) {
        setManualAuthUrl("");
      } else {
        win?.close();
        setManualAuthUrl(res.auth_url);
      }
    })();
  };

  const submitCallback = async () => {
    const callbackUrl = pasteValue.trim();
    if (!callbackUrl) {
      fail(t("请先粘贴完整的回调链接", "Paste the full callback URL first"));
      return;
    }
    if (submittingAuth || authing === srv.name) return;
    setAuthError("");
    setAuthNotice("");
    setSubmittingAuth(true);
    const res = await submitAuth(srv.name, callbackUrl);
    setSubmittingAuth(false);
    if (!res.ok) {
      fail(res.error || useMcpStore.getState().error || t("授权没有完成，请重新发起。", "Authorization did not complete. Start again."));
      return;
    }
    setPasteOpen(false);
    setPasteValue("");
    setAuthNotice(res.note ? res.note : t("授权已完成。", "Authorization complete."));
    if (activeId) await loadRuntime(activeId);
  };

  const cancelAuth = () => {
    setPasteOpen(false);
    setPasteValue("");
    setAuthError("");
    if (activeId) void cancelAuthRequest(activeId, srv.name);
  };

  const doLogout = async () => {
    if (!activeId) return;
    setAuthError("");
    setAuthNotice("");
    if (await logout(activeId, srv.name)) {
      setAuthNotice(t("已清除授权。", "Authorization cleared."));
    } else {
      setAuthError(useMcpStore.getState().error ?? t("清除授权失败", "Failed to clear authorization"));
    }
  };

  const statusText = () => {
    if (srv.disabled) return t("已停用", "Disabled");
    if (!activeId) return t("打开一条对话后可查看授权状态", "Open a conversation to view authorization status");
    if (connected) {
      const n = rt?.tools?.length ?? 0;
      return t(`已连接 · ${n} 个工具`, `Connected · ${n} tools`);
    }
    if (needsAuth) return t("需要授权", "Needs authorization");
    if (failed) return t("连接失败", "Connection failed");
    if (pending) return t("连接中…", "Connecting…");
    return t("尚未连接", "Not connected yet");
  };

  return (
    <div className="mt-1.5 border-t border-line/70 pt-1.5">
      <div className="flex flex-wrap items-center gap-1.5">
        <span
          className={`rounded-full px-1.5 py-0.5 text-[10px] ${
            connected
              ? "bg-emerald-50 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300"
              : needsAuth || failed
                ? "bg-amber-50 text-warn dark:bg-amber-950/30"
                : "bg-panel-strong text-muted"
          }`}
        >
          {statusText()}
        </span>
        {activeId && !srv.disabled && (
          <span className="ml-auto flex items-center gap-1">
            {!connected && (
              <Button size="sm" variant="ghost" disabled={authing === srv.name} onClick={startAuthFlow}>
                {authing === srv.name ? t("授权中…", "Authorizing…") : t("授权", "Authorize")}
              </Button>
            )}
            {connected && (
              <Button size="sm" variant="ghost" disabled={authing === srv.name} onClick={() => void doLogout()}>
                {t("登出", "Sign out")}
              </Button>
            )}
          </span>
        )}
      </div>
      {rt?.error && <p className="mt-1 break-words text-[10.5px] text-warn">{rt.error}</p>}
      {authError && <p className="mt-1 break-words text-[10.5px] leading-relaxed text-warn">{authError}</p>}
      {manualAuthUrl && (
        <p className="mt-1 text-[10.5px] leading-relaxed text-warn">
          {t("浏览器拦住了自动打开的新窗口，请点这里完成授权：", "The browser blocked the new window — open the authorization page here:")}{" "}
          <a href={manualAuthUrl} target="_blank" rel="noopener noreferrer" className="font-medium text-brand underline underline-offset-2">
            {t("打开授权页", "Open authorization page")}
          </a>
        </p>
      )}
      {pasteOpen && (
        <div className="mt-1.5 rounded-lg border border-line bg-panel/50 p-2">
          <p className="text-[10.5px] leading-relaxed text-muted">
            {t(
              "授权后如果浏览器跳到 127.0.0.1 打不开，这是正常现象：请复制地址栏里的完整链接，粘贴到这里完成授权。",
              "If the browser ends up at 127.0.0.1 and cannot connect, that is expected: copy the full URL from the address bar and paste it here to finish authorization.",
            )}
          </p>
          <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
            <input
              className={`${inputClass} min-w-0 flex-1 font-mono text-[11px]`}
              aria-label={t("回调链接", "Callback URL")}
              value={pasteValue}
              onChange={(e) => setPasteValue(e.target.value)}
              placeholder="http://127.0.0.1:.../callback/...?code=...&state=..."
              autoComplete="off"
              spellCheck={false}
              disabled={submittingAuth || authing === srv.name}
            />
            <Button
              size="sm"
              variant="primary"
              disabled={submittingAuth || !pasteValue.trim() || authing === srv.name}
              onClick={() => void submitCallback()}
            >
              {submittingAuth || authing === srv.name ? t("提交中…", "Submitting…") : t("完成授权", "Complete authorization")}
            </Button>
            <Button size="sm" variant="ghost" disabled={submittingAuth} onClick={cancelAuth}>
              {t("取消", "Cancel")}
            </Button>
          </div>
        </div>
      )}
      {authNotice && <p className="mt-1 break-words text-[10.5px] leading-relaxed text-muted">{authNotice}</p>}
    </div>
  );
}
