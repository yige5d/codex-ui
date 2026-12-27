// MCP `openai/form` / `openaiForm` 的原始 JSON 表单卡片。
//
// 标准 form 能转成 AskUserQuestion 时走结构化卡片；这里的 schema 是任意
// JSON Schema，无法可靠地压成单选/多选，所以直接展示 schema 并让用户填写
// 一个 JSON 对象作为 elicitation content。
import { useMemo, useState } from "react";
import type { PermissionPayload } from "../../transport/types";
import { useT } from "../../lib/i18n";
import { Button } from "../common/Button";
import { IconAlert, IconFile } from "../common/Icons";
import type { PermissionReply } from "./PermissionPanel";

interface Props {
  perm: PermissionPayload;
  onReply: (opts: PermissionReply) => void;
}

function asRecord(v: unknown): Record<string, unknown> | null {
  return v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : null;
}

export function McpFormPanel({ perm, onReply }: Props) {
  const t = useT();
  const input = useMemo(() => asRecord(perm.input), [perm.input]);
  const schema = input?.schema;
  const message =
    (typeof input?.message === "string" && input.message.trim()) ||
    perm.description ||
    "";
  const server = typeof input?.server === "string" ? input.server : "";
  const schemaText = useMemo(() => {
    if (schema === undefined) return "";
    try {
      return JSON.stringify(schema, null, 2);
    } catch {
      return String(schema);
    }
  }, [schema]);
  const [text, setText] = useState("{}");
  const [error, setError] = useState("");

  const submit = () => {
    let parsed: unknown;
    try {
      parsed = JSON.parse(text);
    } catch (e) {
      setError(t(`JSON 解析失败：${e instanceof Error ? e.message : String(e)}`, `Invalid JSON: ${e instanceof Error ? e.message : String(e)}`));
      return;
    }
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      setError(t("答案必须是 JSON 对象（{...}）", "The answer must be a JSON object ({...})"));
      return;
    }
    setError("");
    onReply({ allow: true, updatedInput: { content: parsed } });
  };

  const deny = () => {
    onReply({ allow: false, message: t("用户拒绝", "User denied") });
  };

  return (
    <div
      role="dialog"
      aria-label={t("MCP 表单", "MCP form")}
      className="flex max-h-[60dvh] flex-col overflow-hidden rounded-2xl border border-brand/30 bg-panel shadow-sm"
    >
      <div className="flex shrink-0 items-center gap-2 px-3.5 pt-3 text-[13px] font-semibold text-ink">
        <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-brand-soft text-brand">
          <IconFile size={15} />
        </span>
        <span className="shrink-0">{t("MCP 表单", "MCP form")}</span>
        {server && (
          <span className="min-w-0 truncate rounded-full bg-panel-strong px-2 py-0.5 text-[10px] font-normal text-muted">
            {server}
          </span>
        )}
        <span className="ml-auto shrink-0 rounded-full bg-panel-strong px-2 py-0.5 text-[10px] font-normal text-muted">
          {t("待填写", "Input needed")}
        </span>
      </div>

      <div className="dsh-scroll min-h-0 flex-1 overflow-y-auto px-3.5 pb-2">
        {message && <p className="pt-1 text-[12px] leading-relaxed text-ink">{message}</p>}
        {schemaText && (
          <details className="mt-2 rounded-lg border border-line bg-canvas px-2.5 py-2">
            <summary className="cursor-pointer text-[11px] text-muted">
              {t("查看 JSON Schema", "View JSON Schema")}
            </summary>
            <pre className="mt-1.5 max-h-40 overflow-auto whitespace-pre-wrap break-all font-mono text-[10.5px] leading-relaxed text-muted">
              {schemaText}
            </pre>
          </details>
        )}
        <label className="mt-2 block">
          <span className="mb-1 block text-[11.5px] text-muted">{t("回答内容（JSON 对象）", "Answer (JSON object)")}</span>
          <textarea
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              setError("");
            }}
            rows={6}
            spellCheck={false}
            className="w-full resize-y rounded-xl border border-line bg-canvas px-2.5 py-2 font-mono text-[11.5px] leading-relaxed text-ink outline-none focus:border-brand/60"
          />
        </label>
        {error && (
          <p role="status" className="mt-1.5 flex items-start gap-1 text-[11px] text-danger">
            <IconAlert size={12} className="mt-[1px] shrink-0" />
            <span>{error}</span>
          </p>
        )}
      </div>

      <div className="flex shrink-0 items-center gap-2 border-t border-line bg-panel px-3.5 py-3">
        <Button size="sm" variant="primary" onClick={submit}>
          {t("提交回答", "Submit")}
        </Button>
        <Button size="sm" variant="ghost" className="ml-auto" onClick={deny}>
          {t("拒绝", "Deny")}
        </Button>
      </div>
    </div>
  );
}
