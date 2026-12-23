import { Show } from "solid-js";
import aliyun from "@lobehub/icons-static-svg/icons/alibabacloud-color.svg";
import baidu from "@lobehub/icons-static-svg/icons/baidu-color.svg";
import elevenlabs from "@lobehub/icons-static-svg/icons/elevenlabs.svg";
import huawei from "@lobehub/icons-static-svg/icons/huawei-color.svg";
import mimo from "@lobehub/icons-static-svg/icons/xiaomimimo.svg";
import minimax from "@lobehub/icons-static-svg/icons/minimax-color.svg";
import openai from "@lobehub/icons-static-svg/icons/openai.svg";
import tencent from "@lobehub/icons-static-svg/icons/tencentcloud-color.svg";
import volcengine from "@lobehub/icons-static-svg/icons/volcengine-color.svg";
import { Avatar, PlugIcon, ServerIcon, cn } from "../../ui";

const logos = new Map(
  Object.entries({ aliyun, baidu, elevenlabs, huawei, mimo, minimax, openai, tencent, volcengine }),
);

export function ProviderIcon(props: { id: string; size?: "sm" | "md" | "lg"; class?: string }) {
  const logo = () => logos.get(props.id);
  const size = () => props.size ?? "lg";
  const boxClass = () =>
    size() === "sm" ? "size-7 rounded-[7px]" : size() === "md" ? "size-8 rounded-[8px]" : "size-10 rounded-[10px]";
  const iconSize = () => (size() === "sm" ? 15 : size() === "md" ? 16 : 20);

  return (
    <Show
      when={logo()}
      fallback={
        <span
          class={cn(
            "grid shrink-0 place-items-center border border-[var(--dial-border)] bg-[var(--dial-surface)] text-[var(--dial-accent)]",
            boxClass(),
            props.class,
          )}
        >
          <Show when={props.id === "openai_compat"} fallback={<PlugIcon size={iconSize()} />}>
            <ServerIcon size={iconSize()} />
          </Show>
        </span>
      }
    >
      {(src) => <Avatar src={src()} logo size={size()} class={props.class} />}
    </Show>
  );
}
