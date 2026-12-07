import { useEffect, useMemo, useState } from "react";
import { ChevronDown, ChevronRight, Eye, EyeOff } from "lucide-react";
import { FormField, Input, Select, Switch, Textarea, cn } from "../ui";
import type { ConfigField, ParamSpec, VoiceParamOverride } from "../lib/api";

export interface ConfigSchemaFormProps {
  fields: ConfigField[];
  values: Record<string, unknown>;
  secrets: Record<string, string>;
  hasExistingKey?: boolean;
  onValueChange: (key: string, value: unknown) => void;
  onSecretChange: (key: string, value: string) => void;
}

export function ConfigSchemaForm({
  fields,
  values,
  secrets,
  hasExistingKey = false,
  onValueChange,
  onSecretChange,
}: ConfigSchemaFormProps) {
  const [showSecrets, setShowSecrets] = useState<Record<string, boolean>>({});
  const [showAdvanced, setShowAdvanced] = useState(false);

  const basic = fields.filter((f) => !f.advanced);
  const advanced = fields.filter((f) => f.advanced);

  const renderField = (field: ConfigField) => {
    if (field.secret) {
      const visible = Boolean(showSecrets[field.key]);
      return (
        <FormField
          key={field.key}
          label={field.label}
          required={field.required && !hasExistingKey}
          hint={
            hasExistingKey
              ? "已保存加密密钥；留空保持不变，输入新值将更新主密钥"
              : field.hint
          }
        >
          <Input
            type={visible ? "text" : "password"}
            mono
            autoComplete="off"
            value={secrets[field.key] ?? ""}
            placeholder={
              hasExistingKey ? "••••••••（留空保持不变）" : field.placeholder || ""
            }
            onChange={(e) => onSecretChange(field.key, e.target.value)}
            trailing={
              <button
                type="button"
                className="p-1 text-fg-subtle hover:text-fg"
                aria-label={visible ? "隐藏密钥" : "显示密钥"}
                onClick={() =>
                  setShowSecrets((s) => ({ ...s, [field.key]: !s[field.key] }))
                }
              >
                {visible ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
              </button>
            }
          />
        </FormField>
      );
    }

    const raw = values[field.key] ?? field.default ?? "";
    if (field.type === "boolean") {
      return (
        <div key={field.key} className="pt-1">
          <Switch
            label={field.label}
            description={field.hint}
            checked={Boolean(raw)}
            onCheckedChange={(checked) => onValueChange(field.key, checked)}
          />
        </div>
      );
    }
    if (field.type === "select" && field.options?.length) {
      return (
        <FormField key={field.key} label={field.label} required={field.required} hint={field.hint}>
          <Select
            value={String(raw)}
            options={field.options}
            onChange={(e) => onValueChange(field.key, e.target.value)}
          />
        </FormField>
      );
    }
    return (
      <FormField key={field.key} label={field.label} required={field.required} hint={field.hint}>
        <Input
          type={field.type === "number" ? "number" : "text"}
          value={String(raw)}
          placeholder={field.placeholder || ""}
          onChange={(e) =>
            onValueChange(
              field.key,
              field.type === "number"
                ? e.target.value === ""
                  ? ""
                  : Number(e.target.value)
                : e.target.value,
            )
          }
        />
      </FormField>
    );
  };

  return (
    <div className="space-y-3">
      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        {basic.map(renderField)}
      </div>
      {advanced.length > 0 && (
        <div className="border-t border-border-subtle pt-2.5">
          <button
            type="button"
            className="flex items-center gap-1 text-xs font-medium text-fg-muted hover:text-fg"
            onClick={() => setShowAdvanced((v) => !v)}
          >
            {showAdvanced ? (
              <ChevronDown className="h-3.5 w-3.5" />
            ) : (
              <ChevronRight className="h-3.5 w-3.5" />
            )}
            高级连接参数 ({advanced.length})
          </button>
          {showAdvanced && (
            <div className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-2">
              {advanced.map(renderField)}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

/** Merge model-level params/extra_params with optional voice-level param_overrides. */
export function resolveEffectiveParamSpecs(
  base?: Record<string, ParamSpec>,
  override?: Record<string, ParamSpec>,
): Record<string, ParamSpec> {
  const out: Record<string, ParamSpec> = { ...(base || {}) };
  if (override) {
    for (const [k, v] of Object.entries(override)) {
      out[k] = { ...(out[k] || {}), ...v };
    }
  }
  return out;
}

export function resolveEffectiveExtraSpecs(
  modelExtra?: Record<string, ParamSpec>,
  voiceOverride?: VoiceParamOverride,
): Record<string, ParamSpec> {
  return resolveEffectiveParamSpecs(modelExtra, voiceOverride?.extra_params);
}

function formatJSONValue(val: unknown): string {
  if (val === undefined || val === null) return "";
  if (typeof val === "string") return val;
  return JSON.stringify(val, null, 2);
}

function JsonValueField({
  label,
  hint,
  placeholder,
  value,
  onChange,
}: {
  label: string;
  hint?: string;
  placeholder?: string;
  value: unknown;
  onChange: (next: unknown) => void;
}) {
  const serialized = useMemo(() => formatJSONValue(value), [value]);
  const [text, setText] = useState(serialized);
  const [err, setErr] = useState("");

  useEffect(() => {
    if (err) return;
    setText(serialized);
  }, [serialized, err]);

  const handleChange = (raw: string) => {
    setText(raw);
    const trimmed = raw.trim();
    if (!trimmed) {
      setErr("");
      onChange(undefined);
      return;
    }
    const looksJSON =
      trimmed.startsWith("{") ||
      trimmed.startsWith("[") ||
      trimmed.startsWith('"') ||
      trimmed === "true" ||
      trimmed === "false" ||
      trimmed === "null" ||
      /^-?\d+(\.\d+)?$/.test(trimmed);
    if (!looksJSON) {
      setErr("");
      onChange(trimmed);
      return;
    }
    try {
      const parsed = JSON.parse(trimmed);
      setErr("");
      onChange(parsed);
    } catch (e) {
      setErr(e instanceof Error ? e.message : "JSON 语法错误");
    }
  };

  return (
    <FormField label={label} hint={err || hint}>
      <Textarea
        mono
        rows={2}
        invalid={Boolean(err)}
        value={text}
        placeholder={placeholder || ""}
        onChange={(e) => handleChange(e.target.value)}
      />
    </FormField>
  );
}

function StringArrayField({
  label,
  hint,
  placeholder,
  enumOptions,
  compact,
  value,
  onChange,
}: {
  label: string;
  hint?: string;
  placeholder?: string;
  enumOptions?: Array<string | number | boolean>;
  compact?: boolean;
  value: unknown;
  onChange: (next: unknown) => void;
}) {
  const items = useMemo<string[]>(() => {
    if (Array.isArray(value)) return value.map(String);
    if (typeof value === "string" && value.trim()) return [value.trim()];
    return [];
  }, [value]);

  const [text, setText] = useState(() => items.join(", "));

  useEffect(() => {
    setText((prev) => {
      const parsedPrev = prev
        .split(/[,，\n]/)
        .map((s) => s.trim())
        .filter(Boolean);
      if (JSON.stringify(parsedPrev) === JSON.stringify(items)) return prev;
      return items.join(", ");
    });
  }, [items]);

  if (enumOptions && enumOptions.length > 0) {
    return (
      <FormField label={label} hint={hint}>
        <div className="flex flex-wrap gap-1.5 pt-0.5">
          {enumOptions.map((opt) => {
            const s = String(opt);
            const active = items.includes(s);
            return (
              <button
                key={s}
                type="button"
                onClick={() => {
                  const next = active ? items.filter((i) => i !== s) : [...items, s];
                  onChange(next.length > 0 ? next : undefined);
                }}
                className={cn(
                  "rounded-md border px-2 py-1 text-xs font-mono transition-colors",
                  active
                    ? "border-accent-border bg-accent-soft text-accent-text"
                    : "border-border-subtle bg-surface text-fg-muted hover:text-fg",
                )}
              >
                {s}
              </button>
            );
          })}
        </div>
      </FormField>
    );
  }

  return (
    <FormField label={label} hint={hint || "多项可用逗号分隔"}>
      <Input
        controlSize={compact ? "sm" : "md"}
        value={text}
        placeholder={placeholder || "多项用逗号分隔"}
        onChange={(e) => {
          const raw = e.target.value;
          setText(raw);
          const list = raw
            .split(/[,，\n]/)
            .map((s) => s.trim())
            .filter(Boolean);
          onChange(list.length > 0 ? list : undefined);
        }}
      />
    </FormField>
  );
}

function renderParamControl(
  key: string,
  spec: ParamSpec,
  cur: unknown,
  compact: boolean,
  onSet: (nextVal: unknown) => void,
) {
  const label = spec.label ? `${spec.label} (${key})` : key;
  const rangeHint =
    spec.min !== undefined || spec.max !== undefined
      ? `范围 ${spec.min ?? "-∞"} ~ ${spec.max ?? "+∞"}${
          spec.default !== undefined ? ` · 默认 ${String(spec.default)}` : ""
        }`
      : spec.description;

  if (spec.type === "boolean") {
    return (
      <div key={key} className="flex items-center pt-1">
        <Switch
          label={label}
          description={spec.description}
          checked={Boolean(cur ?? spec.default ?? false)}
          onCheckedChange={(checked) => onSet(checked)}
        />
      </div>
    );
  }

  if (spec.type === "array") {
    return (
      <StringArrayField
        key={key}
        label={label}
        hint={spec.description}
        placeholder={spec.placeholder}
        enumOptions={spec.items?.enum}
        compact={compact}
        value={cur}
        onChange={onSet}
      />
    );
  }

  if (spec.type === "json") {
    return (
      <div key={key} className="col-span-full">
        <JsonValueField
          label={label}
          hint={spec.description}
          placeholder={spec.placeholder}
          value={cur}
          onChange={onSet}
        />
      </div>
    );
  }

  if (spec.enum && spec.enum.length > 0) {
    return (
      <FormField key={key} label={label} hint={spec.description}>
        <Select
          controlSize={compact ? "sm" : "md"}
          value={cur !== undefined ? String(cur) : ""}
          placeholder={
            spec.default !== undefined
              ? `默认 (${String(spec.default)})`
              : "不指定（使用厂商默认）"
          }
          options={spec.enum.map((v) => ({
            value: String(v),
            label: String(v),
          }))}
          onChange={(e) => {
            const v = e.target.value;
            if (v === "") return onSet(undefined);
            const matched = spec.enum?.find((item) => String(item) === v);
            onSet(matched !== undefined ? matched : v);
          }}
        />
      </FormField>
    );
  }

  if (spec.type === "number" || spec.type === "integer") {
    const step = spec.type === "integer" ? 1 : 0.1;
    return (
      <FormField key={key} label={label} hint={rangeHint}>
        <Input
          controlSize={compact ? "sm" : "md"}
          type="number"
          min={spec.min}
          max={spec.max}
          step={step}
          value={cur !== undefined ? String(cur) : ""}
          placeholder={
            spec.default !== undefined ? String(spec.default) : spec.placeholder || ""
          }
          onChange={(e) => {
            if (e.target.value === "") return onSet(undefined);
            const n =
              spec.type === "integer"
                ? parseInt(e.target.value, 10)
                : parseFloat(e.target.value);
            if (!Number.isNaN(n)) onSet(n);
          }}
        />
      </FormField>
    );
  }

  return (
    <FormField key={key} label={label} hint={spec.description}>
      <Input
        controlSize={compact ? "sm" : "md"}
        value={cur !== undefined ? String(cur) : ""}
        placeholder={
          spec.placeholder || (spec.default !== undefined ? String(spec.default) : "")
        }
        onChange={(e) => onSet(e.target.value)}
      />
    </FormField>
  );
}

export interface ExtraParamsEditorProps {
  specs?: Record<string, ParamSpec>;
  value: Record<string, unknown>;
  onChange: (next: Record<string, unknown>) => void;
  allowCustomJSON?: boolean;
  compact?: boolean;
}

export function ExtraParamsEditor({
  specs,
  value,
  onChange,
  allowCustomJSON = true,
  compact = false,
}: ExtraParamsEditorProps) {
  const entries = useMemo(() => Object.entries(specs || {}), [specs]);
  const knownKeys = useMemo(() => new Set(entries.map(([k]) => k)), [entries]);

  const unknownEntries = useMemo(
    () => Object.fromEntries(Object.entries(value).filter(([k]) => !knownKeys.has(k))),
    [value, knownKeys],
  );
  const serializedUnknown = useMemo(
    () => (Object.keys(unknownEntries).length > 0 ? JSON.stringify(unknownEntries, null, 2) : ""),
    [unknownEntries],
  );

  const [showRaw, setShowRaw] = useState(() => Object.keys(unknownEntries).length > 0);
  const [rawErr, setRawErr] = useState("");
  const [rawText, setRawText] = useState(() => serializedUnknown);

  // Sync raw JSON textarea whenever external value changes (e.g., opening drawer for another model)
  // without clobbering user input while they have an in-progress syntax error.
  useEffect(() => {
    if (rawErr) return;
    setRawText((prev) => {
      try {
        const prevObj = prev.trim() ? JSON.parse(prev) : {};
        if (JSON.stringify(prevObj) === JSON.stringify(unknownEntries)) {
          return prev;
        }
      } catch {}
      return serializedUnknown;
    });
    if (serializedUnknown) {
      setShowRaw(true);
    }
  }, [serializedUnknown, unknownEntries, rawErr]);

  const setField = (key: string, nextVal: unknown) => {
    const next = { ...value };
    if (nextVal === "" || nextVal === undefined) {
      delete next[key];
    } else {
      next[key] = nextVal;
    }
    onChange(next);
  };

  const setObjectChild = (parentKey: string, subKey: string, nextVal: unknown) => {
    const curObj =
      value[parentKey] && typeof value[parentKey] === "object" && !Array.isArray(value[parentKey])
        ? { ...(value[parentKey] as Record<string, unknown>) }
        : {};
    if (nextVal === "" || nextVal === undefined) {
      delete curObj[subKey];
    } else {
      curObj[subKey] = nextVal;
    }
    if (Object.keys(curObj).length === 0) {
      setField(parentKey, undefined);
    } else {
      setField(parentKey, curObj);
    }
  };

  const applyRawJSON = (text: string) => {
    setRawText(text);
    const trimmed = text.trim();
    if (!trimmed) {
      setRawErr("");
      const kept = Object.fromEntries(
        Object.entries(value).filter(([k]) => knownKeys.has(k)),
      );
      onChange(kept);
      return;
    }
    try {
      const parsed = JSON.parse(trimmed);
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
        setRawErr("必须是 JSON 对象，例如 {\"sample_param\": 1}");
        return;
      }
      setRawErr("");
      const kept = Object.fromEntries(
        Object.entries(value).filter(([k]) => knownKeys.has(k)),
      );
      onChange({ ...kept, ...(parsed as Record<string, unknown>) });
    } catch (e) {
      setRawErr(e instanceof Error ? e.message : "JSON 语法错误");
    }
  };

  return (
    <div className="space-y-3">
      {entries.length > 0 && (
        <div
          className={
            compact
              ? "grid grid-cols-1 gap-2.5 sm:grid-cols-2"
              : "grid grid-cols-1 gap-3 md:grid-cols-2"
          }
        >
          {entries.map(([key, spec]) => {
            if (spec.type === "object" && spec.properties && Object.keys(spec.properties).length > 0) {
              const objVal =
                value[key] && typeof value[key] === "object" && !Array.isArray(value[key])
                  ? (value[key] as Record<string, unknown>)
                  : {};
              const title = spec.label ? `${spec.label} (${key})` : key;
              return (
                <div
                  key={key}
                  className="col-span-full space-y-2.5 rounded-lg border border-border-subtle bg-surface-subtle/35 p-3"
                >
                  <div>
                    <div className="text-xs font-medium text-fg">{title}</div>
                    {spec.description && (
                      <p className="mt-0.5 text-[11px] text-fg-subtle">{spec.description}</p>
                    )}
                  </div>
                  <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                    {Object.entries(spec.properties).map(([subKey, subSpec]) =>
                      renderParamControl(
                        subKey,
                        subSpec,
                        objVal[subKey],
                        compact,
                        (v) => setObjectChild(key, subKey, v),
                      ),
                    )}
                  </div>
                </div>
              );
            }
            return renderParamControl(key, spec, value[key], compact, (v) => setField(key, v));
          })}
        </div>
      )}

      {allowCustomJSON && (
        <div className="pt-1">
          <button
            type="button"
            className="flex items-center gap-1 text-xs font-medium text-fg-muted hover:text-fg"
            onClick={() => setShowRaw((v) => !v)}
          >
            {showRaw ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
            透传自定义厂商私有参数 (JSON extra)
          </button>
          {showRaw && (
            <div className="mt-2 space-y-1">
              <Textarea
                mono
                rows={3}
                invalid={Boolean(rawErr)}
                value={rawText}
                placeholder='{"custom_vendor_param": "value"}'
                onChange={(e) => applyRawJSON(e.target.value)}
              />
              {rawErr ? (
                <p className="text-xs text-danger-text">{rawErr}</p>
              ) : (
                <p className="text-[11px] text-fg-subtle">
                  支持直接透传厂商最新文档中的任意参数，网关会自动保护 model / voice / input 等核心字段不被覆盖。
                </p>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
