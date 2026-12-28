// 应用授权清单的共用行：安装结果横幅与插件详情页展示同一套状态、说明与安全外链。
// 两个视图的排版容器不同（横幅是提示块、详情是组件清单），这里只统一每一行的内容与文案。

import { useT } from "../../../lib/i18n";
import { pluginAppInstallURL } from "../../../lib/codexPlugins";
import { IconExternal } from "../../common/Icons";
import { PluginTag } from "./PluginRow";
import type { CodexPluginApp, CodexPluginAppStatus } from "../../../transport/types";

export function PluginAppAuthItems({
  apps,
  appStatus,
  variant,
}: {
  apps: CodexPluginApp[];
  appStatus?: Record<string, CodexPluginAppStatus>;
  variant: "detail" | "banner";
}) {
  const t = useT();
  return (
    <>
      {apps.map((app) => {
        const status = appStatus?.[app.id];
        const authURL = pluginAppInstallURL(app);
        return (
          <li key={app.id} className="break-words">
            <span className={variant === "banner" ? "text-ink" : ""}>{app.name || app.id}</span>
            {app.category && <span className="text-faint"> · {app.category}</span>}
            {status && (
              <span className="ml-1.5">
                {variant === "detail" ? (
                  <PluginTag tone={status.accessible ? "brand" : "warn"}>
                    {status.accessible ? t("可用", "available") : t("需授权", "needs auth")}
                  </PluginTag>
                ) : status.accessible ? (
                  t("（已可用）", " (available)")
                ) : (
                  t("（仍需授权）", " (needs auth)")
                )}
              </span>
            )}
            {app.description && <span className="text-muted"> — {app.description}</span>}
            {authURL && (
              <>
                {" "}
                <a
                  href={authURL}
                  target="_blank"
                  rel="noopener noreferrer"
                  className={
                    variant === "banner"
                      ? "inline-flex items-center gap-0.5 text-brand underline"
                      : "inline-flex items-center gap-0.5 text-brand hover:underline"
                  }
                >
                  {t("打开授权页", "Open authorization page")}
                  <IconExternal size={10} />
                </a>
              </>
            )}
          </li>
        );
      })}
    </>
  );
}
