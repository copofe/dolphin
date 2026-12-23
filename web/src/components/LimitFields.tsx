import { For } from "solid-js";
import { FormField, Input } from "../ui";
import type { Limits } from "../lib/api";

export const unlimited: Limits = { max_concurrent: 0, rpm_limit: 0 };

export function LimitFields(props: {
  value: Limits;
  onChange: (value: Limits) => void;
}) {
  const fields = ["max_concurrent", "rpm_limit"] as const;
  return (
    <div class="grid grid-cols-2 gap-3">
      <For each={fields}>
        {(field) => {
          const label = field === "max_concurrent" ? "最大并发数" : "每分钟请求上限 (RPM)";
          return (
            <FormField label={label} hint="0 或留空不限制">
              <Input
                type="number"
                mono
                min="0"
                aria-label={label}
                value={String(props.value[field] || "")}
                placeholder="0"
                onInput={(e) => {
                  const raw = e.currentTarget.value.trim();
                  const n = raw === "" ? 0 : Number(raw);
                  if (Number.isSafeInteger(n) && n >= 0) {
                    props.onChange({ ...props.value, [field]: n });
                  }
                }}
              />
            </FormField>
          );
        }}
      </For>
    </div>
  );
}
