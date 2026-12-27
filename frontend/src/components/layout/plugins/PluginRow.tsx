// 插件行：已安装列表与插件市场列表共用的一份外壳（对齐上游 PluginRow）。
//
// 同一行 = 图标框 + 标题（可点开详情）+ 一行标签/说明 + 尾端动作。
// 标题按钮的伪元素铺满整行，尾端开关/按钮用 `z-10` 浮在上面，
// 所以点开关或安装按钮不会顺带打开详情。

import type { ReactNode } from "react";
import { IconPlugin } from "../../common/Icons";

/** 行内的小标签：版本 / 市场 / 状态这类一句话。 */
const TAG_TONE = {
  neutral: "bg-panel-strong text-muted",
  warn: "bg-warn/10 text-warn",
  brand: "bg-brand-soft text-brand",
} as const;

export function PluginTag({
  children,
  tone = "neutral",
  title,
}: {
  children: ReactNode;
  tone?: keyof typeof TAG_TONE;
  title?: string;
}) {
  return (
    <span title={title} className={`shrink-0 rounded-md px-1.5 py-0.5 text-[10px] leading-4 ${TAG_TONE[tone]}`}>
      {children}
    </span>
  );
}

export function PluginRow({
  title,
  titleTitle,
  tags,
  description,
  trailing,
  onOpen,
  openLabel,
}: {
  title: ReactNode;
  /** 悬停提示（完整 id 这类被截断后仍有用的信息）。 */
  titleTitle?: string;
  tags?: ReactNode;
  description?: ReactNode;
  trailing?: ReactNode;
  onOpen?: () => void;
  openLabel?: string;
}) {
  return (
    <li className="group relative -mx-2 flex items-start gap-3 rounded-xl px-2 py-2.5 transition hover:bg-panel/70">
      <span
        aria-hidden
        className="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px] border border-line bg-panel/50 text-muted"
      >
        <IconPlugin size={16} />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1">
          {onOpen ? (
            <button
              type="button"
              onClick={onOpen}
              aria-label={openLabel}
              title={titleTitle}
              className="max-w-full truncate text-left text-[13px] font-medium text-ink after:absolute after:inset-0 after:rounded-xl focus-visible:outline-none focus-visible:after:ring-2 focus-visible:after:ring-brand/40"
            >
              {title}
            </button>
          ) : (
            <span title={titleTitle} className="max-w-full truncate text-[13px] font-medium text-ink">
              {title}
            </span>
          )}
          {tags}
        </div>
        {description && <div className="mt-0.5 break-words text-[11.5px] leading-relaxed text-muted">{description}</div>}
      </div>
      {trailing && <div className="relative z-10 flex shrink-0 items-center gap-1.5">{trailing}</div>}
    </li>
  );
}
