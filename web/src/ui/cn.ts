import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";
import type { KeyboardEvent } from "react";

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

/**
 * Returns true if the keyboard event is a genuine Enter confirmation
 * and NOT an IME (Chinese/Japanese/Korean) composition confirmation keystroke.
 */
export function isImeSafeEnter(event: KeyboardEvent): boolean {
  if (event.key !== "Enter") return false;
  if (event.nativeEvent.isComposing || event.keyCode === 229) return false;
  return true;
}
