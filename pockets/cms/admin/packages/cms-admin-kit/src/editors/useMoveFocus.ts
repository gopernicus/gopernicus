// Keeps keyboard focus on a move button after its item moves. React moves the
// item's existing DOM node (stable keys), but browsers drop focus from a node
// that is detached and reinserted, so the button is refocused after render.
// When the item reaches an end, the button it pressed is disabled, so focus
// goes to the opposite move button.

import { useLayoutEffect, useRef, type RefObject } from "react";

export function useMoveFocus(container: RefObject<HTMLElement | null>) {
  const pending = useRef<{ id: string; dir: "up" | "down" } | null>(null);
  useLayoutEffect(() => {
    const p = pending.current;
    const root = container.current;
    if (!p || !root) return;
    pending.current = null;
    const pick = (dir: string) => root.querySelector<HTMLButtonElement>(`[data-gp-move="${CSS.escape(p.id)}:${dir}"]`);
    const same = pick(p.dir);
    (same && !same.disabled ? same : pick(p.dir === "up" ? "down" : "up"))?.focus();
  });
  return (id: string, dir: "up" | "down") => { pending.current = { id, dir }; };
}
