import { Show } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";
import { PlayIcon } from "./icon";

const ASPECT_CLASSES = {
  "1:1": "aspect-square",
  "3:4": "aspect-[3/4]",
  "4:3": "aspect-[4/3]",
  "9:16": "aspect-[9/16]",
  "16:9": "aspect-video",
};

export interface MediaCardProps {
  title: string;
  subtitle?: string;
  aspect?: keyof typeof ASPECT_CLASSES;
  gradient?: string;
  src?: string;
  onPlay?: () => void;
  class?: string;
}

export function MediaCard(props: MediaCardProps) {
  return (
    <div
      class={cn(
        "group relative flex flex-col justify-end overflow-hidden rounded-[var(--dial-radius-panel)] border border-[var(--dial-border)] p-3",
        props.aspect && ASPECT_CLASSES[props.aspect],
        props.class,
      )}
      style={
        !props.src
          ? {
              background:
                props.gradient ??
                "radial-gradient(circle at 25% 20%, #606eff 0%, #312e81 48%, #111116 100%)",
            }
          : undefined
      }
    >
      <Show when={props.src}>
        <img
          src={props.src}
          alt={props.title}
          class="absolute inset-0 size-full object-cover transition-transform duration-300 group-hover:scale-105"
        />
      </Show>
      <div class="pointer-events-none absolute inset-0 bg-gradient-to-b from-black/5 via-black/20 to-black/75" />
      <Show when={props.onPlay}>
        <button
          type="button"
          onClick={props.onPlay}
          aria-label={`播放 ${props.title}`}
          class="dial-press-icon absolute top-2.5 right-2.5 z-10 flex size-8 items-center justify-center rounded-full border border-white/20 bg-black/65 text-white backdrop-blur-md transition-colors hover:border-transparent hover:bg-[var(--dial-accent)] hover:text-[var(--dial-accent-fg)]"
        >
          <PlayIcon size={13} class="translate-x-[0.5px] fill-current" />
        </button>
      </Show>
      <div class="relative z-10">
        <div class="truncate text-xs font-semibold text-white">{props.title}</div>
        <Show when={props.subtitle}>
          <div class="mt-0.5 truncate font-mono text-[10px] text-white/75">{props.subtitle}</div>
        </Show>
      </div>
    </div>
  );
}

export function MediaGrid(props: { children?: JSX.Element; class?: string }) {
  return (
    <div class={cn("grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3", props.class)}>
      {props.children}
    </div>
  );
}
