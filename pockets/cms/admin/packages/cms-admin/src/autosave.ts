// Autosave: its timing, failure rules and scheduler, free of React and the
// DOM so they are tested with fake timers. The editor saves
// AUTOSAVE_DELAY_MS after the last edit, and at least every
// AUTOSAVE_MAX_WAIT_MS while edits keep coming.

/** The pause after the last edit before a save. */
export const AUTOSAVE_DELAY_MS = 2_000;
/** The longest a stream of edits waits for a save. */
export const AUTOSAVE_MAX_WAIT_MS = 10_000;
/** The first retry's delay; each failure doubles it, up to RETRY_MAX_MS. */
export const RETRY_BASE_MS = 2_000;
export const RETRY_MAX_MS = 30_000;

/** What the autosave status says. Each change of kind is announced once. */
export type AutosaveKind = "saved" | "saving" | "retrying";

/** The delay before retry number failures (1 is the first). */
export function retryDelay(failures: number): number {
  return Math.min(RETRY_BASE_MS * 2 ** Math.max(0, failures - 1), RETRY_MAX_MS);
}

/**
 * Whether a failed save is worth retrying unchanged: the network, a lapsed
 * session (the editor signs in again in another tab), throttling and server
 * faults. A refusal of the edit itself (400), a denial (403), a missing entry
 * (404) and a stale token (409) are not.
 */
export function retryable(status: number | undefined): boolean {
  return status === undefined || status === 401 || status === 408 || status === 429 || status >= 500;
}

/**
 * The status line for a kind: "Saved 10:42 AM" ("Draft saved 10:42 AM" when
 * the entry is live, so the editor knows the site did not change), "Saving…",
 * "Couldn't save — retrying".
 */
export function autosaveText(kind: AutosaveKind, savedAt: string, live = false): string {
  switch (kind) {
    case "saving":
      return "Saving…";
    case "retrying":
      return "Couldn't save — retrying";
    case "saved":
      return `${live ? "Draft saved" : "Saved"} ${savedAt}`;
  }
}

/**
 * The scheduler's state: idle; a save in flight; waiting to retry a
 * transient failure; a refusal it does not resend until the next edit; or
 * stale, when another tab or editor saved since this tab's token (nothing is
 * saved until reset).
 */
export type Phase = "idle" | "saving" | "retrying" | "failed" | "stale";

/** How one save went: written, worth retrying, refused as sent, or stale. */
export type SaveOutcome = "saved" | "retry" | "refused" | "stale";

/** Where the leave guard stands once pending edits had their chance to save. */
export type SettleOutcome = "clean" | "unsaved" | "stale";

export interface Timers {
  set(fn: () => void, ms: number): unknown;
  clear(handle: unknown): void;
}

export interface SchedulerOptions {
  /**
   * Writes the latest values. explicit is true for a save the editor asked
   * for (Publish), false for autosave; only an explicit refusal moves focus.
   * Called only while isDirty().
   */
  save(explicit: boolean): Promise<SaveOutcome>;
  /** Reports whether the editor holds values the server does not. */
  isDirty(): boolean;
  /** Told each change of phase. */
  onPhase(phase: Phase): void;
  /** The timer functions; default the global setTimeout and clearTimeout. */
  timers?: Timers;
}

const globalTimers: Timers = {
  set: (fn, ms) => setTimeout(fn, ms),
  clear: (h) => clearTimeout(h as ReturnType<typeof setTimeout>),
};

/**
 * AutosaveScheduler decides when the editor saves. Saves, and the exclusive
 * actions that must not interleave with them (publish, discard, reload), run
 * one at a time on a single chain.
 *
 * - edited() after each change: a save AUTOSAVE_DELAY_MS after the last one,
 *   and at least every AUTOSAVE_MAX_WAIT_MS. Nothing is scheduled while a
 *   save is in flight (a finished save reschedules if edits arrived), while
 *   retrying (the retry saves the latest), while stale, or during an
 *   exclusive action (it reschedules when done).
 * - A refused save is not resent until the next edit.
 * - A transient failure retries with retryDelay's backoff; a new failure
 *   replaces the pending retry, never adds one.
 */
export class AutosaveScheduler {
  readonly #opts: SchedulerOptions;
  readonly #timers: Timers;
  #phase: Phase = "idle";
  #failures = 0;
  #debounce: unknown = undefined;
  #maxWait: unknown = undefined;
  #retry: unknown = undefined;
  #chain: Promise<unknown> = Promise.resolve();
  #exclusive = 0;
  #editedSinceRefusal = false;
  #leaving = false;
  #disposed = false;

  constructor(opts: SchedulerOptions) {
    this.#opts = opts;
    this.#timers = opts.timers ?? globalTimers;
  }

  get phase(): Phase {
    return this.#phase;
  }

  /** Records an edit and schedules a save when one may be scheduled. */
  edited(): void {
    if (this.#disposed) return;
    if (this.#phase === "failed") this.#editedSinceRefusal = true;
    if (this.#exclusive > 0 || this.#phase === "saving" || this.#phase === "retrying" || this.#phase === "stale") return;
    this.#schedule();
  }

  /**
   * Queues a save of the latest values and resolves when it is done. An
   * explicit flush resends even a refused form and replaces a pending retry.
   */
  flush(explicit = false): Promise<void> {
    this.#clearDebounce();
    if (explicit) this.#clear("retry");
    return this.#enqueue(() => this.#attempt(explicit));
  }

  /**
   * Runs fn on the chain, after any save in flight, with autosave held off
   * until it finishes. fn's saveFirst makes an explicit save inside the
   * action (a nested flush would wait on itself).
   */
  exclusive<T>(fn: (saveFirst: () => Promise<void>) => Promise<T>): Promise<T> {
    this.#exclusive++;
    this.#clearDebounce();
    return this.#enqueue(() => fn(() => this.#attempt(true))).finally(() => {
      this.#exclusive--;
      if (this.#exclusive === 0 && !this.#disposed && (this.#phase === "idle" || this.#phase === "failed") && this.#opts.isDirty()) this.#schedule();
    });
  }

  /** Saves what is pending, then reports whether leaving loses anything. */
  async settle(): Promise<SettleOutcome> {
    await this.flush();
    if (this.#phase === "stale") return "stale";
    return this.#opts.isDirty() ? "unsaved" : "clean";
  }

  /**
   * The final save on leaving the screen: one attempt at what is pending
   * (none for a refusal not edited since), then dispose. Nothing retries,
   * and the outcome is the caller's to report.
   */
  async leave(): Promise<SettleOutcome> {
    if (this.#disposed) return "clean";
    this.#leaving = true;
    this.#clearDebounce();
    this.#clear("retry");
    await this.#enqueue(() => this.#attempt(false));
    const out: SettleOutcome = this.#phase === "stale" ? "stale" : this.#opts.isDirty() ? "unsaved" : "clean";
    this.dispose();
    return out;
  }

  /** Records that a write elsewhere (a publish, a discard) found the token stale. */
  markStale(): void {
    this.#clearDebounce();
    this.#clear("retry");
    this.#setPhase("stale");
  }

  /** Starts over after the editor loaded fresh values (latest, discard). */
  reset(): void {
    this.#clearDebounce();
    this.#clear("retry");
    this.#failures = 0;
    this.#editedSinceRefusal = false;
    this.#setPhase("idle");
  }

  /** Stops for good: no timer fires and no outcome is reported after this. */
  dispose(): void {
    this.#disposed = true;
    this.#clearDebounce();
    this.#clear("retry");
  }

  #enqueue<T>(fn: () => Promise<T>): Promise<T> {
    const next = this.#chain.then(fn);
    this.#chain = next.catch(() => {});
    return next;
  }

  #schedule(): void {
    if (this.#leaving || this.#disposed) return;
    this.#clear("debounce");
    this.#debounce = this.#timers.set(() => this.#fire(), AUTOSAVE_DELAY_MS);
    if (this.#maxWait === undefined) this.#maxWait = this.#timers.set(() => this.#fire(), AUTOSAVE_MAX_WAIT_MS);
  }

  #fire(): void {
    if (this.#disposed) return;
    void this.flush();
  }

  async #attempt(explicit: boolean): Promise<void> {
    if (this.#disposed || this.#phase === "stale") return;
    if (!this.#opts.isDirty()) {
      // The edits a failure held were undone: nothing is pending any more.
      if (this.#phase === "failed" || this.#phase === "retrying") {
        this.#clear("retry");
        this.#setPhase("idle");
      }
      return;
    }
    if (this.#phase === "failed" && !explicit && !this.#editedSinceRefusal) return;
    this.#editedSinceRefusal = false;
    this.#setPhase("saving");
    let outcome: SaveOutcome;
    try {
      outcome = await this.#opts.save(explicit);
    } catch {
      outcome = "retry";
    }
    if (this.#disposed) return;
    switch (outcome) {
      case "saved":
        this.#failures = 0;
        this.#setPhase("idle");
        if (this.#exclusive === 0 && this.#opts.isDirty()) this.#schedule();
        return;
      case "refused":
        this.#setPhase("failed");
        return;
      case "stale":
        this.#clearDebounce();
        this.#clear("retry");
        this.#setPhase("stale");
        return;
      case "retry":
        this.#failures++;
        this.#clearDebounce();
        this.#clear("retry");
        this.#setPhase("retrying");
        if (this.#leaving) return;
        this.#retry = this.#timers.set(() => {
          this.#retry = undefined;
          this.#fire();
        }, retryDelay(this.#failures));
        return;
    }
  }

  #setPhase(p: Phase): void {
    if (this.#phase === p) return;
    this.#phase = p;
    this.#opts.onPhase(p);
  }

  #clearDebounce(): void {
    this.#clear("debounce");
    this.#clear("maxWait");
  }

  #clear(which: "debounce" | "maxWait" | "retry"): void {
    if (which === "debounce" && this.#debounce !== undefined) {
      this.#timers.clear(this.#debounce);
      this.#debounce = undefined;
    } else if (which === "maxWait" && this.#maxWait !== undefined) {
      this.#timers.clear(this.#maxWait);
      this.#maxWait = undefined;
    } else if (which === "retry" && this.#retry !== undefined) {
      this.#timers.clear(this.#retry);
      this.#retry = undefined;
    }
  }
}
