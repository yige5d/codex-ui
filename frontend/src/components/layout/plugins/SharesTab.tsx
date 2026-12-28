// 「插件 → 分享」：我创建的分享列表（plugin/share/list）。
//
// 分享依赖 ChatGPT 官方账号；没有登录时这里只显示引导，不把整页插件功能拖挂。

import { useState } from "react";
import { useT } from "../../../lib/i18n";
import { copyText } from "../../../lib/clipboard";
import {
  pluginDisplayName,
  pluginShareDiscoverability,
  pluginShareDiscoverabilityLabel,
  pluginSharePrincipalTypeLabel,
  pluginShareRemoteID,
  pluginShareRoleLabel,
  safeExternalUrl,
} from "../../../lib/codexPlugins";
import { useAppStore } from "../../../store/useAppStore";
import { Button } from "../../common/Button";
import { IconAlert, IconExternal, IconRefresh, IconTrash } from "../../common/Icons";
import { PluginTag } from "./PluginRow";
import type { CodexPluginShareItem } from "../../../transport/types";

export function SharesTab({
  shares,
  loaded,
  loading,
  authRequired,
  error,
  disabled,
  onRetry,
  onOpen,
  onUpdate,
  onEditAccess,
  onDelete,
}: {
  shares: CodexPluginShareItem[];
  loaded: boolean;
  loading: boolean;
  authRequired: boolean;
  error: string | null;
  disabled: boolean;
  onRetry: () => void;
  onOpen: (item: CodexPluginShareItem) => void;
  onUpdate: (item: CodexPluginShareItem) => void;
  onEditAccess: (item: CodexPluginShareItem) => void;
  onDelete: (item: CodexPluginShareItem) => void;
}) {
  const t = useT();
  const showToast = useAppStore((s) => s.showToast);
  const [copyError, setCopyError] = useState<{ key: string; message: string } | null>(null);

  if (authRequired) {
    return (
      <div className="rounded-lg border border-warn/40 bg-warn/10 px-3 py-2.5 text-[11.5px] leading-relaxed text-warn">
        <p className="flex items-start gap-1.5 font-medium">
          <IconAlert size={13} className="mt-0.5 shrink-0" />
          {t("插件分享需要 ChatGPT 官方账号登录", "Plugin sharing requires a ChatGPT account")}
        </p>
        <p className="mt-1 text-warn/90">
          {t(
            "请先到「设置 → 模型」完成 ChatGPT 账号登录；API key 模式不支持远程分享。本地插件与工作区市场仍可正常使用。",
            "Sign in with a ChatGPT account in Settings → Models first; API key mode does not support remote sharing. Local and workspace marketplaces still work.",
          )}
        </p>
      </div>
    );
  }

  if (error) {
    return (
      <div className="flex flex-wrap items-start justify-between gap-2 rounded-lg border border-danger/40 bg-danger/5 px-2.5 py-2 text-[11.5px] leading-relaxed text-danger">
        <span className="min-w-0 break-words">{error}</span>
        <Button size="sm" variant="ghost" onClick={onRetry} icon={<IconRefresh size={12} />}>
          {t("重试", "Retry")}
        </Button>
      </div>
    );
  }

  if (!loaded || loading) {
    return <p className="py-8 text-center text-[12px] text-muted">{t("读取分享列表…", "Loading shares…")}</p>;
  }

  if (shares.length === 0) {
    return (
      <div className="py-14 text-center">
        <p className="text-[13px] font-medium text-ink">{t("还没有创建任何分享", "No shares yet")}</p>
        <p className="mx-auto mt-1 max-w-sm text-[11.5px] leading-relaxed text-muted">
          {t(
            "在插件的已安装列表或详情页里打开本地插件，就能把它分享到 ChatGPT 工作区。",
            "Open a local plugin from the Installed list or its details to share it to your ChatGPT workspace.",
          )}
        </p>
      </div>
    );
  }

  return (
    <ul className="space-y-2.5">
      {shares.map((item) => {
        const p = item.plugin;
        const name = pluginDisplayName(p);
        const remoteID = pluginShareRemoteID(p);
        const rowKey = remoteID || p.id;
        const discoverability = pluginShareDiscoverability(p);
        const shareURL = safeExternalUrl(p.share_context?.share_url);
        const principals = p.share_context?.share_principals || [];
        return (
          <li key={rowKey} className="rounded-xl border border-line bg-panel/50 px-3 py-2.5">
            <div className="flex flex-wrap items-start justify-between gap-2">
              <button
                type="button"
                onClick={() => onOpen(item)}
                title={p.id}
                className="min-w-0 break-all text-left text-[12.5px] font-medium text-ink hover:underline"
              >
                {name || p.id}
              </button>
              <div className="flex shrink-0 flex-wrap items-center gap-1">
                {p.local_version || p.version ? <PluginTag>{p.local_version || p.version}</PluginTag> : null}
                {discoverability && (
                  <PluginTag tone="brand">{pluginShareDiscoverabilityLabel(discoverability, t)}</PluginTag>
                )}
                {p.share_context?.remote_version && (
                  <PluginTag title={t("远端版本", "Remote version")}>{p.share_context.remote_version}</PluginTag>
                )}
              </div>
            </div>

            <div className="mt-1 space-y-0.5 text-[10.5px] leading-relaxed text-muted">
              {p.id !== name && <div className="break-all font-mono">{p.id}</div>}
              {item.local_plugin_path && (
                <div className="break-all font-mono text-faint">{item.local_plugin_path}</div>
              )}
              {principals.length > 0 && (
                <div className="break-words">
                  {t("共享对象：", "Shared with: ")}
                  {principals
                    .map(
                      (pr) =>
                        `${pr.name || pr.principal_id}（${pluginSharePrincipalTypeLabel(pr.principal_type, t)} · ${pluginShareRoleLabel(pr.role, t)}）`,
                    )
                    .join("、")}
                </div>
              )}
            </div>

            {shareURL && (
              <div className="mt-1.5 flex flex-wrap items-center gap-2 text-[11px]">
                <a
                  href={shareURL}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex min-w-0 items-center gap-1 break-all text-brand hover:underline"
                >
                  <IconExternal size={11} className="shrink-0" />
                  {shareURL}
                </a>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => {
                    setCopyError(null);
                    void copyText(shareURL).then((ok) => {
                      if (ok) {
                        showToast(t("已复制分享链接", "Share link copied"));
                      } else {
                        setCopyError({
                          key: rowKey,
                          message: t(
                            "复制失败，请长按链接手动复制",
                            "Copy failed — long-press the link to copy manually",
                          ),
                        });
                      }
                    });
                  }}
                >
                  {t("复制链接", "Copy link")}
                </Button>
              </div>
            )}
            {copyError?.key === rowKey && (
              <p role="alert" className="mt-1 text-[10.5px] leading-relaxed text-danger">
                {copyError.message}
              </p>
            )}

            <div className="mt-2 flex flex-wrap items-center gap-1 border-t border-line pt-2">
              <Button size="sm" variant="secondary" disabled={disabled} onClick={() => onUpdate(item)}>
                {t("更新分享内容", "Update contents")}
              </Button>
              <Button size="sm" variant="ghost" disabled={disabled} onClick={() => onEditAccess(item)}>
                {t("编辑可见范围", "Edit access")}
              </Button>
              <Button
                size="sm"
                variant="ghost"
                disabled={disabled}
                onClick={() => onDelete(item)}
                icon={<IconTrash size={12} />}
              >
                {t("删除分享", "Delete share")}
              </Button>
            </div>
          </li>
        );
      })}
    </ul>
  );
}
