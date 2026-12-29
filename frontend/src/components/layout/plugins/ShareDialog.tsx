// 插件分享弹窗：创建/更新分享内容，以及修改已有分享的可见范围与共享对象。
//
// Codex 的 plugin/share/save 创建时只接受 PRIVATE / UNLISTED；LISTED 只能创建后
// 通过 updateTargets 修改，所以分成两个弹窗。共享对象没有目录搜索 RPC，只能手动填
// user/group 的 principalId + reader/editor，放在默认收起的高级区里。

import { useMemo, useState } from "react";
import { useT } from "../../../lib/i18n";
import {
  buildShareTargets,
  pluginDisplayName,
  pluginSharePrincipalTypeLabel,
  pluginShareRemoteID,
  pluginShareRoleLabel,
  shareTargetDraftsFromPlugin,
  type CodexPluginShareTargetDraft,
  type CodexPluginShareTargetInput,
} from "../../../lib/codexPlugins";
import { Button } from "../../common/Button";
import { Dialog } from "../../common/Dialog";
import { IconPlus, IconTrash } from "../../common/Icons";
import { Select } from "../../common/Select";
import type { CodexPlugin, CodexPluginShareItem } from "../../../transport/types";

type DraftRow = CodexPluginShareTargetDraft & { key: string };

let draftSeq = 0;
function nextRow(initial?: Partial<CodexPluginShareTargetDraft>): DraftRow {
  draftSeq += 1;
  return {
    key: `share-target-${draftSeq}`,
    principal_type: initial?.principal_type ?? "user",
    principal_id: initial?.principal_id ?? "",
    role: initial?.role ?? "reader",
  };
}

function shareTargetsValidation(
  rows: DraftRow[],
  t: (zh: string, en: string) => string,
): { targets: CodexPluginShareTargetInput[]; error: string | null } {
  const built = buildShareTargets(rows);
  if (!built.valid) {
    return {
      targets: [],
      error: t(
        "共享对象需要填写主体 ID，类型只支持用户/组，角色只支持只读/编辑。",
        "Share targets need a principal ID and only support user/group and reader/editor.",
      ),
    };
  }
  return { targets: built.targets, error: null };
}

function FormError({ message }: { message: string | null }) {
  if (!message) return null;
  return (
    <p role="alert" className="rounded-lg border border-danger/40 bg-danger/5 px-2.5 py-2 text-[11px] text-danger">
      {message}
    </p>
  );
}

function ShareTargetsEditor({
  rows,
  onChange,
  disabled,
}: {
  rows: DraftRow[];
  onChange: (rows: DraftRow[]) => void;
  disabled: boolean;
}) {
  const t = useT();
  return (
    <div className="space-y-1.5">
      {rows.map((row, index) => (
        <div key={row.key} className="flex flex-wrap items-center gap-1.5">
          <Select
            value={row.principal_type}
            ariaLabel={t("共享对象类型", "Share target type")}
            disabled={disabled}
            options={[
              { value: "user", label: t("用户", "User") },
              { value: "group", label: t("组", "Group") },
            ]}
            onChange={(value) => {
              const next = [...rows];
              next[index] = { ...row, principal_type: value };
              onChange(next);
            }}
          />
          <input
            value={row.principal_id}
            disabled={disabled}
            onChange={(e) => {
              const next = [...rows];
              next[index] = { ...row, principal_id: e.target.value };
              onChange(next);
            }}
            placeholder={t("主体 ID", "Principal ID")}
            aria-label={t("共享对象 ID", "Share target ID")}
            className="min-w-[7rem] flex-1 rounded-lg border border-line-strong bg-canvas px-2.5 py-1.5 font-mono text-[11.5px] text-ink outline-none transition placeholder:text-faint focus:border-brand/60"
          />
          <Select
            value={row.role}
            ariaLabel={t("共享角色", "Share role")}
            disabled={disabled}
            options={[
              { value: "reader", label: t("只读", "Reader") },
              { value: "editor", label: t("可编辑", "Editor") },
            ]}
            onChange={(value) => {
              const next = [...rows];
              next[index] = { ...row, role: value };
              onChange(next);
            }}
          />
          <Button
            size="sm"
            variant="ghost"
            disabled={disabled}
            aria-label={t("移除共享对象", "Remove share target")}
            icon={<IconTrash size={12} />}
            onClick={() => onChange(rows.filter((r) => r.key !== row.key))}
          >
            {""}
          </Button>
        </div>
      ))}
      <Button
        size="sm"
        variant="ghost"
        disabled={disabled}
        icon={<IconPlus size={12} />}
        onClick={() => onChange([...rows, nextRow()])}
      >
        {t("添加共享对象", "Add share target")}
      </Button>
    </div>
  );
}

function DiscoverabilityRadio({
  value,
  onChange,
  disabled,
  allowListed,
}: {
  value: string;
  onChange: (value: string) => void;
  disabled: boolean;
  allowListed: boolean;
}) {
  const t = useT();
  const options: { value: string; label: string; hint: string; disabled?: boolean }[] = [
    {
      value: "PRIVATE",
      label: t("私有（PRIVATE）", "Private (PRIVATE)"),
      hint: t("仅自己可访问，分享链接只对已授予对象生效。", "Only you can access it."),
    },
    {
      value: "UNLISTED",
      label: t("未列出链接（UNLISTED）", "Unlisted (UNLISTED)"),
      hint: t("拿到链接且在当前工作区的人只读访问。", "Anyone in the workspace with the link can read it."),
    },
    {
      value: "LISTED",
      label: t("列出（LISTED）", "Listed (LISTED)"),
      hint: allowListed
        ? t("出现在工作区插件目录中。", "Listed in the workspace plugin directory.")
        : t("当前工作区不允许发布到目录。", "Publishing to workspace directory is not allowed."),
      disabled: !allowListed,
    },
  ];
  return (
    <div className="space-y-1.5">
      {options.map((opt) => (
        <label
          key={opt.value}
          className={`flex items-start gap-2 rounded-[10px] border px-2.5 py-2 text-[11.5px] ${
            opt.disabled
              ? "cursor-not-allowed border-line bg-panel/40 text-faint"
              : value === opt.value
                ? "cursor-pointer border-brand/50 bg-brand-soft text-ink"
                : "cursor-pointer border-line bg-panel/60 text-ink hover:border-line-strong"
          }`}
        >
          <input
            type="radio"
            name="share-discoverability"
            value={opt.value}
            checked={value === opt.value}
            disabled={disabled || opt.disabled}
            onChange={() => onChange(opt.value)}
            className="mt-0.5 accent-brand"
          />
          <span className="min-w-0">
            <span className="block font-medium">{opt.label}</span>
            <span className="mt-0.5 block text-[10.5px] leading-relaxed text-muted">{opt.hint}</span>
          </span>
        </label>
      ))}
    </div>
  );
}

export function ShareDialog({
  target,
  busy,
  onClose,
  onSubmit,
}: {
  target: CodexPlugin;
  /** 已有分享时走更新内容；否则创建新分享。 */
  busy: boolean;
  onClose: () => void;
  onSubmit: (payload: {
    remotePluginId?: string;
    discoverability: string;
    shareTargets: CodexPluginShareTargetInput[];
  }) => void;
}) {
  const t = useT();
  const name = pluginDisplayName(target);
  const remoteID = pluginShareRemoteID(target);
  const updating = Boolean(remoteID);
  const [discoverability, setDiscoverability] = useState("PRIVATE");
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [rows, setRows] = useState<DraftRow[]>([]);
  const [formError, setFormError] = useState<string | null>(null);

  const submit = () => {
    if (updating) {
      onSubmit({ remotePluginId: remoteID, discoverability: "", shareTargets: [] });
      return;
    }
    const validation = shareTargetsValidation(rows, t);
    if (validation.error) {
      setFormError(validation.error);
      return;
    }
    setFormError(null);
    onSubmit({ discoverability, shareTargets: validation.targets });
  };

  return (
    <Dialog
      open
      onClose={onClose}
      label={updating ? t("更新插件分享", "Update plugin share") : t("分享插件", "Share plugin")}
      title={updating ? t("更新插件分享", "Update plugin share") : t("分享插件", "Share plugin")}
      size="md"
      bodyClassName="px-4 py-3.5"
      footer={
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>{t("取消", "Cancel")}</Button>
          <Button variant="primary" disabled={busy} onClick={submit}>
            {updating ? t("更新分享", "Update share") : t("创建分享", "Create share")}
          </Button>
        </div>
      }
    >
      <div className="space-y-3.5">
        <div className="min-w-0">
          <div className="break-all font-mono text-[12.5px] text-ink">{target.id}</div>
          {name && name !== target.id && <p className="mt-0.5 text-[11.5px] text-muted">{name}</p>}
        </div>

        <p className="rounded-lg border border-warn/40 bg-warn/10 px-2.5 py-2 text-[11px] leading-relaxed text-warn">
          {t(
            "分享会把插件目录打包上传到你的 ChatGPT 工作区并生成分享链接。请确认插件内容可以上传，且只分享给你信任的人。",
            "Sharing uploads the plugin directory to your ChatGPT workspace and creates a share link. Make sure its contents are safe to upload and only share with people you trust.",
          )}
        </p>

        {updating ? (
          <p className="text-[11.5px] leading-relaxed text-muted">
            {t(
              "将用当前本地插件内容更新已有分享；可见范围与共享对象请到「分享」页签单独修改。",
              "This uploads the current local plugin contents to update the existing share. Change visibility and targets in the Share tab.",
            )}
          </p>
        ) : (
          <>
            <div>
              <p className="mb-1.5 text-[11.5px] font-medium text-ink">{t("可见范围", "Visibility")}</p>
              <DiscoverabilityRadio
                value={discoverability}
                onChange={setDiscoverability}
                disabled={busy}
                allowListed={false}
              />
            </div>
            <div>
              <button
                type="button"
                className="text-[11.5px] text-brand hover:underline"
                onClick={() => setShowAdvanced((v) => !v)}
                aria-expanded={showAdvanced}
              >
                {showAdvanced ? t("收起共享对象", "Hide share targets") : t("高级：指定共享对象", "Advanced: share targets")}
              </button>
              {showAdvanced && (
                <div className="mt-2">
                  <ShareTargetsEditor rows={rows} onChange={setRows} disabled={busy} />
                </div>
              )}
            </div>
          </>
        )}

        <FormError message={formError} />
      </div>
    </Dialog>
  );
}

export function ShareTargetsDialog({
  item,
  busy,
  onClose,
  onSubmit,
}: {
  item: CodexPluginShareItem;
  busy: boolean;
  onClose: () => void;
  onSubmit: (discoverability: string, targets: CodexPluginShareTargetInput[]) => void;
}) {
  const t = useT();
  const plugin = item.plugin;
  const name = pluginDisplayName(plugin);
  const remoteID = pluginShareRemoteID(plugin);
  const initialDiscoverability = useMemo(() => {
    const raw = (plugin.share_context?.discoverability || "PRIVATE").toUpperCase();
    return raw === "UNLISTED" || raw === "LISTED" ? raw : "PRIVATE";
  }, [plugin.share_context?.discoverability]);
  const allowListed = plugin.share_context?.can_publish_to_workspace !== false;
  const [discoverability, setDiscoverability] = useState(initialDiscoverability);
  const [rows, setRows] = useState<DraftRow[]>(() => {
    const drafts = shareTargetDraftsFromPlugin(plugin);
    if (drafts.length === 0) return [];
    return drafts.map((d) => nextRow(d));
  });
  const [formError, setFormError] = useState<string | null>(null);

  const submit = () => {
    if (!remoteID) {
      setFormError(t("缺少分享标识，无法更新。", "Missing share id."));
      return;
    }
    const validation = shareTargetsValidation(rows, t);
    if (validation.error) {
      setFormError(validation.error);
      return;
    }
    setFormError(null);
    onSubmit(discoverability, validation.targets);
  };

  const readonlyPrincipals = (plugin.share_context?.share_principals || []).filter(
    (p) =>
      p.principal_type === "workspace" ||
      p.role === "owner" ||
      (p.principal_type !== "user" && p.principal_type !== "group"),
  );

  return (
    <Dialog
      open
      onClose={onClose}
      label={t("编辑分享权限", "Edit share access")}
      title={t("编辑分享权限", "Edit share access")}
      size="md"
      bodyClassName="px-4 py-3.5"
      footer={
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>{t("取消", "Cancel")}</Button>
          <Button variant="primary" disabled={busy} onClick={submit}>
            {t("保存权限", "Save access")}
          </Button>
        </div>
      }
    >
      <div className="space-y-3.5">
        <div className="min-w-0">
          <div className="break-all font-mono text-[12.5px] text-ink">{plugin.id}</div>
          {name && name !== plugin.id && <p className="mt-0.5 text-[11.5px] text-muted">{name}</p>}
        </div>
        <div>
          <p className="mb-1.5 text-[11.5px] font-medium text-ink">{t("可见范围", "Visibility")}</p>
          <DiscoverabilityRadio
            value={discoverability}
            onChange={setDiscoverability}
            disabled={busy}
            allowListed={allowListed}
          />
        </div>
        <div>
          <p className="mb-1.5 text-[11.5px] font-medium text-ink">{t("共享对象", "Share targets")}</p>
          <ShareTargetsEditor rows={rows} onChange={setRows} disabled={busy} />
        </div>
        {readonlyPrincipals.length > 0 && (
          <div className="rounded-[10px] border border-line bg-panel/60 px-2.5 py-2 text-[10.5px] leading-relaxed text-muted">
            <p className="font-medium text-ink">{t("由 Codex 自动管理", "Managed by Codex")}</p>
            <ul className="mt-0.5 space-y-0.5">
              {readonlyPrincipals.map((p) => (
                <li key={`${p.principal_type}:${p.principal_id}:${p.role}`} className="break-all">
                  {p.name || p.principal_id} · {pluginSharePrincipalTypeLabel(p.principal_type, t)} ·{" "}
                  {pluginShareRoleLabel(p.role, t)}
                </li>
              ))}
            </ul>
          </div>
        )}
        <FormError message={formError} />
      </div>
    </Dialog>
  );
}
