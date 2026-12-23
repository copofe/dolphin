import { For, Show } from "solid-js";
import { cn } from "./cn";

export type AgentOrbPreset = "nova" | "void" | "jade" | "bloom" | "silk" | "flare";
export type AvatarPalette = "black" | "white" | "purple" | "cyan" | "mint" | "pink" | "orange" | "brown";

const AGENT_GRADIENTS: Record<AgentOrbPreset, string> = {
  nova: "radial-gradient(circle at 30% 25%, #a5b4fc, #606eff 48%, #1e1b4b 100%)",
  void: "radial-gradient(circle at 32% 28%, #52525b, #27272a 50%, #09090b 100%)",
  jade: "radial-gradient(circle at 30% 25%, #6ee7b7, #0d9488 52%, #042f2e 100%)",
  bloom: "radial-gradient(circle at 30% 25%, #fbcfe8, #ec4899 50%, #4c0519 100%)",
  silk: "radial-gradient(circle at 30% 25%, #e2e8f0, #94a3b8 55%, #334155 100%)",
  flare: "radial-gradient(circle at 30% 25%, #fde68a, #f97316 52%, #431407 100%)",
};

const PALETTE_CLASSES: Record<AvatarPalette, string> = {
  black: "bg-[#161618] text-white border-white/15",
  white: "bg-[#f4f4f5] text-[#18181b] border-black/10",
  purple: "bg-[var(--dial-purple-bg)] text-[var(--dial-purple)] border-[var(--dial-purple)]/25",
  cyan: "bg-[var(--dial-cyan-bg)] text-[var(--dial-cyan)] border-[var(--dial-cyan)]/25",
  mint: "bg-[var(--dial-mint-bg)] text-[var(--dial-mint)] border-[var(--dial-mint)]/25",
  pink: "bg-[var(--dial-pink-bg)] text-[var(--dial-pink)] border-[var(--dial-pink)]/25",
  orange: "bg-[var(--dial-orange-bg)] text-[var(--dial-orange)] border-[var(--dial-orange)]/25",
  brown: "bg-[var(--dial-brown-bg)] text-[var(--dial-brown)] border-[var(--dial-brown)]/25",
};

const SIZE_CLASSES = {
  xs: "size-5 text-[9px]",
  sm: "size-6 text-[10px]",
  md: "size-8 text-xs",
  lg: "size-10 text-sm",
  xl: "size-14 text-base",
};

export interface AvatarProps {
  src?: string;
  alt?: string;
  initials?: string;
  agent?: AgentOrbPreset;
  palette?: AvatarPalette;
  size?: keyof typeof SIZE_CLASSES;
  logo?: boolean;
  class?: string;
}

export function Avatar(props: AvatarProps) {
  const sizeClass = () => SIZE_CLASSES[props.size ?? "md"];
  return (
    <span
      aria-label={props.alt}
      aria-hidden={!props.alt ? "true" : undefined}
      style={props.agent ? { background: AGENT_GRADIENTS[props.agent] } : undefined}
      class={cn(
        "inline-flex shrink-0 items-center justify-center overflow-hidden border font-semibold uppercase select-none",
        props.logo ? "rounded-[10px] border-[var(--dial-border)] bg-white/95 p-1.5" : "rounded-full",
        !props.agent && !props.logo && (props.palette ? PALETTE_CLASSES[props.palette] : "border-[var(--dial-border)] bg-[var(--dial-quiet)] text-[var(--dial-text-label)]"),
        props.agent && "border-white/20 shadow-[inset_0_1px_2px_rgba(255,255,255,0.35)]",
        sizeClass(),
        props.class,
      )}
    >
      <Show
        when={props.src}
        fallback={
          <Show
            when={props.initials}
            fallback={
              <Show when={!props.agent}>
                <svg
                  class="size-[55%] opacity-60"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.8"
                  stroke-linecap="round"
                >
                  <circle cx="12" cy="8" r="4" />
                  <path d="M5 20a7 7 0 0 1 14 0" />
                </svg>
              </Show>
            }
          >
            {props.initials!.slice(0, 2)}
          </Show>
        }
      >
        <img
          src={props.src}
          alt={props.alt ?? ""}
          class={cn("size-full", props.logo ? "object-contain" : "object-cover")}
        />
      </Show>
    </span>
  );
}

export function AvatarGroup(props: {
  items: AvatarProps[];
  max?: number;
  size?: AvatarProps["size"];
  class?: string;
}) {
  const max = () => props.max ?? 4;
  const visible = () => props.items.slice(0, max());
  const overflow = () => Math.max(0, props.items.length - max());

  return (
    <div class={cn("flex items-center -space-x-2", props.class)}>
      <For each={visible()}>
        {(item) => (
          <Avatar
            {...item}
            size={props.size ?? item.size ?? "md"}
            class={cn("ring-2 ring-[var(--dial-bg-panel)]", item.class)}
          />
        )}
      </For>
      <Show when={overflow() > 0}>
        <span
          class={cn(
            "inline-flex shrink-0 items-center justify-center rounded-full bg-[var(--dial-quiet-hover)] font-mono font-semibold text-[var(--dial-text-root)] ring-2 ring-[var(--dial-bg-panel)]",
            SIZE_CLASSES[props.size ?? "md"],
          )}
        >
          +{overflow()}
        </span>
      </Show>
    </div>
  );
}
