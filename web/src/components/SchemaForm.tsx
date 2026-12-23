import { For, Show, createEffect, createMemo, createSignal } from "solid-js";
import {
  Chip,
  DialFolder,
  DialSlider,
  DialSwitch,
  EyeIcon,
  EyeOffIcon,
  FormField,
  Input,
  Select,
  Textarea,
  cn,
} from "../ui";
import type { ConfigField, ParamSpec, VoiceParamOverride } from "../lib/api";

export interface ConfigSchemaFormProps {
  fields: ConfigField[];
  values: Record<string, unknown>;
  configuredSecretKeys?: string[];
  onValueChange: (key: string, value: unknown) => void;
}

export function ConfigSchemaForm(props: ConfigSchemaFormProps) {
  const [showSecrets, setShowSecrets] = createSignal<Record<string, boolean>>({});
  const basic = createMemo(() => props.fields.filter((f) => !f.advanced));
  const advanced = createMemo(() => props.fields.filter((f) => f.advanced));
  const configuredSecrets = () => props.configuredSecretKeys ?? [];

  const renderField = (field: ConfigField) => {
    if (field.secret) {
      const visible = () => Boolean(showSecrets()[field.key]);
      const isSaved = () => configuredSecrets().includes(field.key);
      const isPendingClear = () => props.values[field.key] === null;
      const currentValue = () => String(props.values[field.key] ?? "");
      const showClearAction = () => isSaved() && !currentValue();
      const secretHint = () =>
        isPendingClear() && currentValue() === ""
          ? "保存账号后清空该凭据"
          : isSaved()
            ? field.hint
              ? `${field.hint} · 已保存加密凭据，留空保持不变`
              : "已加密保存，留空保持不变"
            : field.hint;

      return (
        <FormField
          label={field.label}
          required={field.required && !isSaved()}
          hint={secretHint()}
        >
          <div class="relative flex h-9 items-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] transition-colors hover:bg-[var(--dial-surface-hover)] focus-within:bg-[var(--dial-surface-hover)] focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-ring">
            <input
              type={visible() ? "text" : "password"}
              autocomplete="off"
              autocapitalize="none"
              spellcheck={false}
              value={currentValue()}
              placeholder={
                isPendingClear()
                  ? "保存后将清空（或输入新值替代）"
                  : isSaved()
                    ? "••••••••（已保存，留空保持不变）"
                    : field.placeholder || ""
              }
              onInput={(e) => props.onValueChange(field.key, e.currentTarget.value || undefined)}
              class="h-full min-w-0 flex-1 bg-transparent px-3 font-mono text-[13px] text-[var(--dial-text-primary)] placeholder:font-sans placeholder:text-[var(--dial-text-tertiary)] outline-none"
            />
            <div class="flex shrink-0 items-center gap-1 pr-1.5">
              <Show when={showClearAction()}>
                <button
                  type="button"
                  class={cn(
                    "rounded px-1.5 py-0.5 text-[11px] font-medium transition-colors",
                    isPendingClear()
                      ? "bg-[var(--dial-warning-bg)] text-[var(--dial-warning)]"
                      : "text-[var(--dial-text-secondary)] hover:bg-[var(--dial-quiet)] hover:text-[var(--dial-error)]",
                  )}
                  onClick={() => props.onValueChange(field.key, isPendingClear() ? undefined : null)}
                >
                  {isPendingClear() ? "撤销" : "清空"}
                </button>
              </Show>
              <button
                type="button"
                class="inline-flex size-7 items-center justify-center rounded text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]"
                aria-pressed={visible() ? "true" : "false"}
                aria-label={visible() ? "隐藏密钥" : "显示密钥"}
                onClick={() =>
                  setShowSecrets((s) => ({ ...s, [field.key]: !s[field.key] }))
                }
              >
                <Show when={visible()} fallback={<EyeIcon size={14} />}>
                  <EyeOffIcon size={14} />
                </Show>
              </button>
            </div>
          </div>
        </FormField>
      );
    }

    const raw = () => props.values[field.key] ?? field.default ?? "";
    if (field.type === "boolean") {
      return (
        <div class="pt-1">
          <DialSwitch
            label={field.label}
            description={field.hint}
            checked={Boolean(raw())}
            onCheckedChange={(checked) => props.onValueChange(field.key, checked)}
          />
        </div>
      );
    }
    if (field.type === "select" && field.options?.length) {
      return (
        <FormField label={field.label} required={field.required} hint={field.hint}>
          <Select
            value={String(raw())}
            onChange={(e) => props.onValueChange(field.key, e.currentTarget.value)}
          >
            <For each={field.options}>
              {(opt) => <option value={opt.value}>{opt.label}</option>}
            </For>
          </Select>
        </FormField>
      );
    }
    if (field.type === "textarea") {
      return (
        <FormField
          label={field.label}
          required={field.required}
          hint={field.hint}
          class="md:col-span-2"
        >
          <Textarea
            rows={3}
            value={String(raw())}
            placeholder={field.placeholder || ""}
            onInput={(e) => props.onValueChange(field.key, e.currentTarget.value)}
          />
        </FormField>
      );
    }
    return (
      <FormField label={field.label} required={field.required} hint={field.hint}>
        <Input
          type={field.type === "number" ? "number" : "text"}
          mono={field.type === "number"}
          value={String(raw())}
          placeholder={field.placeholder || ""}
          onInput={(e) =>
            props.onValueChange(
              field.key,
              field.type === "number"
                ? e.currentTarget.value === ""
                  ? ""
                  : Number(e.currentTarget.value)
                : e.currentTarget.value,
            )
          }
        />
      </FormField>
    );
  };

  return (
    <div class="space-y-3">
      <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
        <For each={basic()}>{(field) => renderField(field)}</For>
      </div>
      <Show when={advanced().length > 0}>
        <DialFolder title={`高级连接参数 (${advanced().length})`}>
          <div class="grid grid-cols-1 gap-3 pt-1 md:grid-cols-2">
            <For each={advanced()}>{(field) => renderField(field)}</For>
          </div>
        </DialFolder>
      </Show>
    </div>
  );
}

export function resolveEffectiveParamSpecs(
  base?: Record<string, ParamSpec>,
  override?: Record<string, ParamSpec>,
): Record<string, ParamSpec> {
  const out: Record<string, ParamSpec> = { ...(base || {}) };
  if (override) {
    for (const [k, v] of Object.entries(override)) {
      out[k] = v;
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

function parseStrictNumber(raw: string, isInteger: boolean): number | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  const n = Number(trimmed);
  if (!Number.isFinite(n)) return null;
  if (isInteger && !Number.isInteger(n)) return null;
  return n;
}

function parseArrayToken(token: string, itemType?: ParamSpec["type"]): unknown {
  if (itemType === "integer") {
    const n = parseStrictNumber(token, true);
    return n === null ? token : n;
  }
  if (itemType === "number") {
    const n = parseStrictNumber(token, false);
    return n === null ? token : n;
  }
  if (itemType === "boolean") {
    if (token === "true") return true;
    if (token === "false") return false;
  }
  return token;
}

export function formatParamHint(description?: string): string | undefined {
  if (!description) return undefined;
  const text = description.trim().replace(/[。.]$/, "");
  return text || undefined;
}

function ParamHint(props: { raw?: string; text?: string }) {
  return (
    <Show when={props.text}>
      <p
        title={props.raw && props.raw !== props.text ? props.raw : undefined}
        class="line-clamp-2 text-[11px] leading-snug text-[var(--dial-text-tertiary)]"
      >
        {props.text}
      </p>
    </Show>
  );
}

function JsonValueField(props: {
  label: string;
  keyHint?: string;
  hint?: string;
  rawHint?: string;
  placeholder?: string;
  value: unknown;
  requireObject?: boolean;
  onChange: (next: unknown) => void;
  onValidityChange?: (valid: boolean) => void;
}) {
  const serialized = createMemo(() => formatJSONValue(props.value));
  const [text, setText] = createSignal(serialized());
  const [err, setErr] = createSignal("");
  let focused = false;

  createEffect(
    () => [serialized(), err()] as const,
    ([s, e]) => {
      if (!e && !focused) setText(s);
    },
  );

  createEffect(
    () => !err(),
    (valid) => props.onValidityChange?.(valid),
  );

  function handleChange(raw: string) {
    setText(raw);
    const trimmed = raw.trim();
    if (!trimmed) {
      setErr("");
      props.onChange(undefined);
      return;
    }
    if (props.requireObject) {
      try {
        const parsed = JSON.parse(trimmed);
        if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
          setErr('必须是 JSON 对象，例如 {"key": "value"}');
          return;
        }
        setErr("");
        props.onChange(parsed);
      } catch (e) {
        setErr(e instanceof Error ? e.message : "JSON 语法错误");
      }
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
      props.onChange(trimmed);
      return;
    }
    try {
      const parsed = JSON.parse(trimmed);
      setErr("");
      props.onChange(parsed);
    } catch (e) {
      setErr(e instanceof Error ? e.message : "JSON 语法错误");
    }
  }

  return (
    <div class="space-y-1.5">
      <div class="flex items-baseline justify-between gap-2">
        <span class="text-xs font-medium text-[var(--dial-text-secondary)]">{props.label}</span>
        <Show when={props.keyHint}>
          <span class="truncate font-mono text-[10px] text-[var(--dial-text-tertiary)]">
            {props.keyHint}
          </span>
        </Show>
      </div>
      <Textarea
        rows={2}
        invalid={Boolean(err())}
        class="font-mono text-xs"
        value={text()}
        placeholder={props.placeholder || (props.requireObject ? '{"key": "value"}' : "")}
        onFocus={() => {
          focused = true;
        }}
        onBlur={() => {
          focused = false;
          if (!err()) setText(serialized());
        }}
        onInput={(e) => handleChange(e.currentTarget.value)}
      />
      <Show when={err()} fallback={<ParamHint raw={props.rawHint} text={props.hint} />}>
        <p role="alert" class="text-[11px] text-[var(--dial-error)]">
          {err()}
        </p>
      </Show>
    </div>
  );
}

function ArrayParamField(props: {
  label: string;
  keyHint?: string;
  hint?: string;
  rawHint?: string;
  placeholder?: string;
  itemType?: ParamSpec["type"];
  enumOptions?: Array<string | number | boolean>;
  value: unknown;
  onChange: (next: unknown) => void;
}) {
  const items = createMemo<unknown[]>(() => {
    if (Array.isArray(props.value)) return props.value;
    if (typeof props.value === "string" && props.value.trim()) {
      return [parseArrayToken(props.value.trim(), props.itemType)];
    }
    return [];
  });

  const lineDelimited = createMemo(() =>
    Boolean(
      props.placeholder?.includes("data:") ||
        props.hint?.includes("data:") ||
        items().some((i) => String(i).includes(",")),
    ),
  );
  const joinSep = () => (lineDelimited() ? "\n" : ", ");
  const [text, setText] = createSignal(items().map(String).join(joinSep()));
  let focused = false;

  createEffect(
    () => items().map(String).join(joinSep()),
    (joined) => {
      if (!focused) setText(joined);
    },
  );

  function handleRawChange(raw: string) {
    setText(raw);
    const splitRe =
      lineDelimited() || raw.includes("data:") || raw.includes("\n") ? /\r?\n/ : /[,，\n]/;
    const list = raw
      .split(splitRe)
      .map((s) => s.trim())
      .filter(Boolean)
      .map((s) => parseArrayToken(s, props.itemType));
    props.onChange(list.length > 0 ? list : undefined);
  }

  return (
    <Show
      when={props.enumOptions && props.enumOptions.length > 0}
      fallback={
        <Show
          when={lineDelimited()}
          fallback={
            <div class="space-y-1.5">
              <div class="flex items-baseline justify-between gap-2">
                <span class="text-xs font-medium text-[var(--dial-text-secondary)]">
                  {props.label}
                </span>
                <Show when={props.keyHint}>
                  <span class="truncate font-mono text-[10px] text-[var(--dial-text-tertiary)]">
                    {props.keyHint}
                  </span>
                </Show>
              </div>
              <Input
                value={text()}
                placeholder={props.placeholder || "多项用逗号分隔"}
                onFocus={() => {
                  focused = true;
                }}
                onBlur={() => {
                  focused = false;
                }}
                onInput={(e) => handleRawChange(e.currentTarget.value)}
              />
              <ParamHint raw={props.rawHint} text={props.hint || "多项可用逗号或换行分隔"} />
            </div>
          }
        >
          <div class="col-span-full space-y-1.5">
            <div class="flex items-baseline justify-between gap-2">
              <span class="text-xs font-medium text-[var(--dial-text-secondary)]">
                {props.label}
              </span>
              <Show when={props.keyHint}>
                <span class="truncate font-mono text-[10px] text-[var(--dial-text-tertiary)]">
                  {props.keyHint}
                </span>
              </Show>
            </div>
            <Textarea
              rows={3}
              class="font-mono text-xs"
              value={text()}
              placeholder={props.placeholder || "每行输入一项"}
              onFocus={() => {
                focused = true;
              }}
              onBlur={() => {
                focused = false;
              }}
              onInput={(e) => handleRawChange(e.currentTarget.value)}
            />
            <ParamHint raw={props.rawHint} text={props.hint || "每行一项"} />
          </div>
        </Show>
      }
    >
      <div class="space-y-1.5">
        <div class="flex items-baseline justify-between gap-2">
          <span class="text-xs font-medium text-[var(--dial-text-secondary)]">{props.label}</span>
          <Show when={props.keyHint}>
            <span class="truncate font-mono text-[10px] text-[var(--dial-text-tertiary)]">
              {props.keyHint}
            </span>
          </Show>
        </div>
        <div class="flex flex-wrap gap-1">
          <For each={props.enumOptions!}>
            {(opt) => {
              const s = String(opt);
              const active = () => items().map(String).includes(s);
              return (
                <Chip
                  selected={active()}
                  class="h-6 px-2 font-mono text-[11px]"
                  onClick={() => {
                    const next = active()
                      ? items().filter((i) => String(i) !== s)
                      : [...items(), opt];
                    props.onChange(next.length > 0 ? next : undefined);
                  }}
                >
                  {s}
                </Chip>
              );
            }}
          </For>
        </div>
        <ParamHint raw={props.rawHint} text={props.hint} />
      </div>
    </Show>
  );
}

function ParamControl(props: {
  paramKey: string;
  spec: ParamSpec;
  cur: unknown;
  compact?: boolean;
  onSet: (nextVal: unknown) => void;
  onValidityChange?: (fieldKey: string, valid: boolean) => void;
}) {
  const shortLabel = () => props.spec.label || props.paramKey;
  const keyHint = () => (props.spec.label ? props.paramKey : undefined);
  const cleanHint = () => formatParamHint(props.spec.description);
  const rangePart = () =>
    props.spec.min !== undefined || props.spec.max !== undefined
      ? `范围 ${props.spec.min ?? "-∞"} ~ ${props.spec.max ?? "+∞"}${
          props.spec.default !== undefined ? ` · 默认 ${String(props.spec.default)}` : ""
        }`
      : "";
  const combinedHint = () => [cleanHint(), rangePart()].filter(Boolean).join(" · ") || undefined;

  if (props.spec.type === "boolean") {
    return (
      <div class="space-y-1">
        <div class="flex items-center gap-1.5">
          <DialSwitch
            class="flex-1"
            label={shortLabel()}
            checked={Boolean(props.cur ?? props.spec.default ?? false)}
            onCheckedChange={(checked) => props.onSet(checked)}
          />
          <Show when={props.cur !== undefined}>
            <button
              type="button"
              class="shrink-0 rounded px-1.5 py-1 text-[11px] text-[var(--dial-text-tertiary)] hover:bg-[var(--dial-surface)] hover:text-[var(--dial-text-root)]"
              onClick={() => props.onSet(undefined)}
            >
              重置
            </button>
          </Show>
        </div>
        <ParamHint raw={props.spec.description} text={cleanHint()} />
      </div>
    );
  }

  if (props.spec.type === "array") {
    return (
      <ArrayParamField
        label={shortLabel()}
        keyHint={keyHint()}
        hint={cleanHint()}
        rawHint={props.spec.description}
        placeholder={props.spec.placeholder}
        itemType={props.spec.items?.type}
        enumOptions={props.spec.items?.enum}
        value={props.cur}
        onChange={props.onSet}
      />
    );
  }

  if (props.spec.type === "json" || props.spec.type === "object") {
    return (
      <div class="col-span-full">
        <JsonValueField
          label={shortLabel()}
          keyHint={keyHint()}
          hint={cleanHint()}
          rawHint={props.spec.description}
          placeholder={props.spec.placeholder}
          value={props.cur}
          requireObject={props.spec.type === "object"}
          onChange={props.onSet}
          onValidityChange={(valid) => props.onValidityChange?.(props.paramKey, valid)}
        />
      </div>
    );
  }

  if (props.spec.enum && props.spec.enum.length > 0) {
    const opts = props.spec.enum.filter((v) => String(v) !== "");
    return (
      <div class="space-y-1.5">
        <div class="flex items-baseline justify-between gap-2">
          <span class="text-xs font-medium text-[var(--dial-text-secondary)]">{shortLabel()}</span>
          <Show when={keyHint()}>
            <span class="truncate font-mono text-[10px] text-[var(--dial-text-tertiary)]">
              {keyHint()}
            </span>
          </Show>
        </div>
        <Select
          value={props.cur !== undefined ? String(props.cur) : ""}
          onChange={(e) => {
            const v = e.currentTarget.value;
            if (v === "") return props.onSet(undefined);
            const matched = props.spec.enum?.find((item) => String(item) === v);
            props.onSet(matched !== undefined ? matched : v);
          }}
        >
          <option value="">
            {props.spec.default !== undefined && String(props.spec.default) !== ""
              ? `默认 (${String(props.spec.default)})`
              : "不指定（默认）"}
          </option>
          <For each={opts}>{(v) => <option value={String(v)}>{String(v)}</option>}</For>
        </Select>
        <ParamHint raw={props.spec.description} text={cleanHint()} />
      </div>
    );
  }

  if (props.spec.type === "number" || props.spec.type === "integer") {
    const hasBounds =
      typeof props.spec.min === "number" &&
      typeof props.spec.max === "number" &&
      props.spec.max > props.spec.min;

    if (hasBounds) {
      const numVal = () => {
        if (typeof props.cur === "number" && Number.isFinite(props.cur)) return props.cur;
        if (typeof props.spec.default === "number") return props.spec.default;
        return props.spec.min!;
      };
      const step = () =>
        props.spec.type === "integer" ? 1 : props.spec.max! - props.spec.min! <= 4 ? 0.05 : 0.1;
      return (
        <div class="space-y-1">
          <div class="flex items-center justify-between gap-1.5">
            <DialSlider
              class="flex-1"
              label={shortLabel()}
              value={numVal()}
              min={props.spec.min}
              max={props.spec.max}
              step={step()}
              onChange={(n) => props.onSet(n)}
            />
            <Show when={props.cur !== undefined}>
              <button
                type="button"
                class="shrink-0 rounded px-1.5 py-1 text-[11px] text-[var(--dial-text-tertiary)] hover:bg-[var(--dial-surface)] hover:text-[var(--dial-text-root)]"
                onClick={() => props.onSet(undefined)}
              >
                重置
              </button>
            </Show>
          </div>
          <ParamHint raw={props.spec.description} text={cleanHint()} />
        </div>
      );
    }

    const isInt = props.spec.type === "integer";
    return (
      <div class="space-y-1.5">
        <div class="flex items-baseline justify-between gap-2">
          <span class="text-xs font-medium text-[var(--dial-text-secondary)]">{shortLabel()}</span>
          <Show when={keyHint()}>
            <span class="truncate font-mono text-[10px] text-[var(--dial-text-tertiary)]">
              {keyHint()}
            </span>
          </Show>
        </div>
        <Input
          mono
          type="text"
          inputmode={isInt ? "numeric" : "decimal"}
          value={props.cur !== undefined ? String(props.cur) : ""}
          placeholder={
            props.spec.default !== undefined
              ? String(props.spec.default)
              : props.spec.placeholder || ""
          }
          onInput={(e) => {
            const raw = e.currentTarget.value.trim();
            if (!raw) {
              props.onValidityChange?.(props.paramKey, true);
              props.onSet(undefined);
              return;
            }
            const n = parseStrictNumber(raw, isInt);
            if (n !== null) {
              props.onValidityChange?.(props.paramKey, true);
              props.onSet(n);
            } else {
              props.onValidityChange?.(props.paramKey, false);
            }
          }}
        />
        <ParamHint raw={props.spec.description} text={combinedHint()} />
      </div>
    );
  }

  return (
    <div class="space-y-1.5">
      <div class="flex items-baseline justify-between gap-2">
        <span class="text-xs font-medium text-[var(--dial-text-secondary)]">{shortLabel()}</span>
        <Show when={keyHint()}>
          <span class="truncate font-mono text-[10px] text-[var(--dial-text-tertiary)]">
            {keyHint()}
          </span>
        </Show>
      </div>
      <Input
        value={props.cur !== undefined ? String(props.cur) : ""}
        placeholder={
          props.spec.placeholder ||
          (props.spec.default !== undefined ? String(props.spec.default) : "")
        }
        onInput={(e) => props.onSet(e.currentTarget.value)}
      />
      <ParamHint raw={props.spec.description} text={cleanHint()} />
    </div>
  );
}

export interface ExtraParamsEditorProps {
  specs?: Record<string, ParamSpec>;
  value: Record<string, unknown>;
  onChange: (next: Record<string, unknown>) => void;
  onValidationChange?: (hasError: boolean) => void;
  allowCustomJSON?: boolean;
  compact?: boolean;
}

export function ExtraParamsEditor(props: ExtraParamsEditorProps) {
  const entries = createMemo(() => Object.entries(props.specs || {}));
  const knownKeys = createMemo(() => new Set(entries().map(([k]) => k)));
  const unknownEntries = createMemo(() =>
    Object.fromEntries(Object.entries(props.value).filter(([k]) => !knownKeys().has(k))),
  );
  const serializedUnknown = createMemo(() =>
    Object.keys(unknownEntries()).length > 0 ? JSON.stringify(unknownEntries(), null, 2) : "",
  );

  const [rawErr, setRawErr] = createSignal("");
  const [rawText, setRawText] = createSignal(serializedUnknown());
  const [invalidFields, setInvalidFields] = createSignal<Record<string, boolean>>({});
  let rawFocused = false;

  function handleFieldValidity(fieldKey: string, valid: boolean) {
    setInvalidFields((prev) => {
      if (valid) {
        if (!prev[fieldKey]) return prev;
        const next = { ...prev };
        delete next[fieldKey];
        return next;
      }
      if (prev[fieldKey]) return prev;
      return { ...prev, [fieldKey]: true };
    });
  }

  createEffect(
    () => Boolean(rawErr()) || Object.keys(invalidFields()).length > 0,
    (hasErr) => props.onValidationChange?.(hasErr),
  );

  createEffect(
    () => [serializedUnknown(), rawErr()] as const,
    ([ser, err]) => {
      if (!err && !rawFocused) setRawText(ser);
    },
  );

  function setField(key: string, nextVal: unknown) {
    const next = { ...props.value };
    if (nextVal === "" || nextVal === undefined) delete next[key];
    else next[key] = nextVal;
    props.onChange(next);
  }

  function setObjectChild(parentKey: string, subKey: string, nextVal: unknown) {
    const existing = props.value[parentKey];
    const curObj =
      existing && typeof existing === "object" && !Array.isArray(existing)
        ? { ...(existing as Record<string, unknown>) }
        : {};
    if (nextVal === "" || nextVal === undefined) delete curObj[subKey];
    else curObj[subKey] = nextVal;
    setField(parentKey, Object.keys(curObj).length === 0 ? undefined : curObj);
  }

  function applyRawJSON(text: string) {
    setRawText(text);
    const trimmed = text.trim();
    if (!trimmed) {
      setRawErr("");
      props.onChange(
        Object.fromEntries(Object.entries(props.value).filter(([k]) => knownKeys().has(k))),
      );
      return;
    }
    try {
      const parsed = JSON.parse(trimmed);
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
        setRawErr('必须是 JSON 对象，例如 {"sample_param": 1}');
        return;
      }
      setRawErr("");
      const kept = Object.fromEntries(
        Object.entries(props.value).filter(([k]) => knownKeys().has(k)),
      );
      props.onChange({ ...kept, ...(parsed as Record<string, unknown>) });
    } catch (e) {
      setRawErr(e instanceof Error ? e.message : "JSON 语法错误");
    }
  }

  return (
    <div class="space-y-3">
      <Show when={entries().length > 0}>
        <div
          class={
            props.compact
              ? "flex flex-col gap-3.5"
              : "grid grid-cols-1 gap-3 md:grid-cols-2"
          }
        >
          <For each={entries()}>
            {([key, spec]) => {
              if (
                spec.type === "object" &&
                spec.properties &&
                Object.keys(spec.properties).length > 0
              ) {
                const objVal = () => {
                  const v = props.value[key];
                  return v && typeof v === "object" && !Array.isArray(v)
                    ? (v as Record<string, unknown>)
                    : {};
                };
                return (
                  <div class="col-span-full space-y-2.5 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] bg-[var(--dial-surface-subtle)] p-3">
                    <div class="flex items-baseline justify-between gap-2">
                      <span class="text-xs font-semibold text-[var(--dial-text-root)]">
                        {spec.label || key}
                      </span>
                      <Show when={spec.label}>
                        <span class="truncate font-mono text-[10px] text-[var(--dial-text-tertiary)]">
                          {key}
                        </span>
                      </Show>
                    </div>
                    <div
                      class={
                        props.compact
                          ? "flex flex-col gap-2.5"
                          : "grid grid-cols-1 gap-2.5 sm:grid-cols-2"
                      }
                    >
                      <For each={Object.entries(spec.properties)}>
                        {([subKey, subSpec]) => (
                          <ParamControl
                            paramKey={subKey}
                            spec={subSpec}
                            cur={objVal()[subKey]}
                            compact={props.compact}
                            onSet={(v) => setObjectChild(key, subKey, v)}
                            onValidityChange={handleFieldValidity}
                          />
                        )}
                      </For>
                    </div>
                    <ParamHint raw={spec.description} text={formatParamHint(spec.description)} />
                  </div>
                );
              }
              return (
                <ParamControl
                  paramKey={key}
                  spec={spec}
                  cur={props.value[key]}
                  compact={props.compact}
                  onSet={(v) => setField(key, v)}
                  onValidityChange={handleFieldValidity}
                />
              );
            }}
          </For>
        </div>
      </Show>

      <Show when={props.allowCustomJSON !== false}>
        <DialFolder
          title="自定义 JSON 参数 (extra)"
          defaultOpen={Object.keys(unknownEntries()).length > 0}
        >
          <div class="space-y-1.5 pt-1">
            <Textarea
              rows={3}
              invalid={Boolean(rawErr())}
              class="font-mono text-xs"
              value={rawText()}
              placeholder='{"custom_vendor_param": "value"}'
              onFocus={() => {
                rawFocused = true;
              }}
              onBlur={() => {
                rawFocused = false;
                if (!rawErr()) setRawText(serializedUnknown());
              }}
              onInput={(e) => applyRawJSON(e.currentTarget.value)}
            />
            <Show
              when={rawErr()}
              fallback={
                <p class="text-[11px] text-[var(--dial-text-secondary)]">
                  支持直接透传供应商最新文档中的任意参数，网关会自动保护 model / voice / input
                  等核心字段不被覆盖。
                </p>
              }
            >
              <p class="text-xs text-[var(--dial-error)]">{rawErr()}</p>
            </Show>
          </div>
        </DialFolder>
      </Show>
    </div>
  );
}
