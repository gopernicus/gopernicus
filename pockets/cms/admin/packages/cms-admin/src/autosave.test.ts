import { test } from "node:test";
import assert from "node:assert/strict";
import { AUTOSAVE_DELAY_MS, AUTOSAVE_MAX_WAIT_MS, AutosaveScheduler, autosaveText, retryable, retryDelay, RETRY_MAX_MS, type Phase, type SaveOutcome, type Timers } from "./autosave.ts";

test("retries back off from 2 s, doubling to a 30 s cap", () => {
  assert.deepEqual([1, 2, 3, 4, 5, 6, 20].map(retryDelay), [2_000, 4_000, 8_000, 16_000, RETRY_MAX_MS, RETRY_MAX_MS, RETRY_MAX_MS]);
});

test("only transient failures retry", () => {
  for (const s of [undefined, 401, 408, 429, 500, 503]) assert.equal(retryable(s), true, String(s));
  for (const s of [400, 403, 404, 409, 413]) assert.equal(retryable(s), false, String(s));
});

test("the status line names the state", () => {
  assert.equal(autosaveText("saved", "10:42 AM"), "Saved 10:42 AM");
  assert.equal(autosaveText("saving", ""), "Saving…");
  assert.equal(autosaveText("retrying", ""), "Couldn't save — retrying");
});

// fakeClock drives AutosaveScheduler's timers by hand.
class FakeClock implements Timers {
  now = 0;
  #next = 1;
  #pending = new Map<number, { at: number; fn: () => void }>();
  set(fn: () => void, ms: number): unknown {
    const id = this.#next++;
    this.#pending.set(id, { at: this.now + ms, fn });
    return id;
  }
  clear(handle: unknown): void {
    this.#pending.delete(handle as number);
  }
  get pending(): number {
    return this.#pending.size;
  }
  /** Advances time, firing due timers in order and letting promises settle between them. */
  async advance(ms: number): Promise<void> {
    const end = this.now + ms;
    for (;;) {
      let due: [number, { at: number; fn: () => void }] | undefined;
      for (const entry of this.#pending) if (entry[1].at <= end && (!due || entry[1].at < due[1].at)) due = entry;
      if (!due) break;
      this.#pending.delete(due[0]);
      this.now = due[1].at;
      due[1].fn();
      await settle();
    }
    this.now = end;
    await settle();
  }
}

const settle = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve();
};

function harness(outcomes: SaveOutcome[] | ((n: number) => SaveOutcome)) {
  const clock = new FakeClock();
  const calls: { at: number; explicit: boolean }[] = [];
  const phases: Phase[] = [];
  let version = 0;
  let saved = 0;
  let hold: Promise<void> | undefined;
  const s = new AutosaveScheduler({
    timers: clock,
    isDirty: () => version !== saved,
    onPhase: (p) => phases.push(p),
    async save(explicit) {
      calls.push({ at: clock.now, explicit });
      const sent = version;
      if (hold) await hold;
      const outcome = typeof outcomes === "function" ? outcomes(calls.length) : (outcomes[calls.length - 1] ?? "saved");
      if (outcome === "saved") saved = sent;
      return outcome;
    },
  });
  return {
    s, clock, calls, phases,
    edit() {
      version++;
      s.edited();
    },
    undo() {
      version = saved;
    },
    holdSaves() {
      let release!: () => void;
      hold = new Promise((r) => (release = r));
      return () => {
        hold = undefined;
        release();
      };
    },
  };
}

test("scheduler: saves AUTOSAVE_DELAY_MS after the last edit, and by AUTOSAVE_MAX_WAIT_MS while edits keep coming", async () => {
  const h = harness([]);
  h.edit();
  await h.clock.advance(1_000);
  h.edit();
  await h.clock.advance(AUTOSAVE_DELAY_MS - 1);
  assert.equal(h.calls.length, 0);
  await h.clock.advance(1);
  assert.deepEqual(h.calls.map((c) => c.at), [3_000]);

  const g = harness([]);
  for (let t = 0; t < 12_000; t += 1_000) {
    g.edit();
    await g.clock.advance(1_000);
  }
  assert.equal(g.calls[0]?.at, AUTOSAVE_MAX_WAIT_MS);
});

test("scheduler: a refused save is sent once, and again only after the next edit", async () => {
  const h = harness(["refused"]);
  h.edit();
  await h.clock.advance(20_000);
  assert.equal(h.calls.length, 1);
  assert.equal(h.s.phase, "failed");
  assert.equal(h.clock.pending, 0, "no timer left behind after a refusal");
  h.edit();
  await h.clock.advance(AUTOSAVE_DELAY_MS);
  assert.equal(h.calls.length, 2);
  assert.equal(h.s.phase, "idle");
});

test("scheduler: an edit during a save schedules nothing until it lands; then the edit gets its own save", async () => {
  const h = harness([]);
  const release = h.holdSaves();
  h.edit();
  await h.clock.advance(AUTOSAVE_DELAY_MS);
  assert.equal(h.s.phase, "saving");
  h.edit();
  await h.clock.advance(30_000);
  assert.equal(h.calls.length, 1, "nothing is sent while a save is in flight");
  assert.equal(h.clock.pending, 0);
  release();
  await settle();
  assert.equal(h.s.phase, "idle");
  assert.equal(h.calls.length, 1);
  await h.clock.advance(AUTOSAVE_DELAY_MS);
  assert.equal(h.calls.length, 2, "the edit made during the save got its own save");
  assert.equal(await h.s.settle(), "clean");
});

test("scheduler: transient failures back off 2s, 4s, 8s, 16s, 30s and never stack", async () => {
  const h = harness(() => "retry");
  h.edit();
  await h.clock.advance(AUTOSAVE_DELAY_MS);
  h.edit(); // an edit while retrying does not add a timer
  await h.clock.advance(70_000);
  const gaps = h.calls.slice(1).map((c, i) => c.at - (h.calls[i]?.at ?? 0));
  assert.deepEqual(gaps, [2_000, 4_000, 8_000, 16_000, 30_000]);
  assert.equal(h.clock.pending, 1, "exactly one retry pending");
});

test("scheduler: stale stops all saving until reset", async () => {
  const h = harness(["stale"]);
  h.edit();
  await h.clock.advance(AUTOSAVE_DELAY_MS);
  h.edit();
  await h.clock.advance(60_000);
  assert.equal(h.calls.length, 1);
  assert.equal(await h.s.settle(), "stale");
  h.s.reset();
  h.edit();
  await h.clock.advance(AUTOSAVE_DELAY_MS);
  assert.equal(h.calls.length, 2);
});

test("scheduler: an exclusive action holds autosave off and reschedules after", async () => {
  const h = harness([]);
  let finish!: () => void;
  const action = h.s.exclusive(() => new Promise<void>((r) => (finish = r)));
  await settle();
  h.edit();
  await h.clock.advance(30_000);
  assert.equal(h.calls.length, 0, "no save during the action");
  finish();
  await action;
  await h.clock.advance(AUTOSAVE_DELAY_MS);
  assert.equal(h.calls.length, 1, "the edit saves after the action");
});

test("scheduler: an exclusive action waits for a save in flight, and saveFirst saves explicitly", async () => {
  const h = harness([]);
  const release = h.holdSaves();
  h.edit();
  await h.clock.advance(AUTOSAVE_DELAY_MS);
  const order: string[] = [];
  const action = h.s.exclusive(async (saveFirst) => {
    order.push("action");
    await saveFirst();
  });
  await settle();
  assert.deepEqual(order, [], "the action waits for the save in flight");
  h.edit();
  release();
  await action;
  assert.deepEqual(order, ["action"]);
  assert.deepEqual(h.calls.map((c) => c.explicit), [false, true]);
});

test("scheduler: settle flushes pending edits and reports what is left", async () => {
  const ok = harness([]);
  ok.edit();
  assert.equal(await ok.s.settle(), "clean");
  assert.equal(ok.calls.length, 1);
  const bad = harness(["retry"]);
  bad.edit();
  assert.equal(await bad.s.settle(), "unsaved");
});

test("scheduler: nothing fires or reports after dispose", async () => {
  const h = harness([]);
  const release = h.holdSaves();
  h.edit();
  await h.clock.advance(AUTOSAVE_DELAY_MS);
  h.s.dispose();
  const before = h.phases.length;
  release();
  await settle();
  h.edit();
  await h.clock.advance(60_000);
  assert.equal(h.calls.length, 1);
  assert.equal(h.phases.length, before, "no phase change after dispose");
});

test("scheduler: leave makes one last attempt, retries nothing, and reports what was lost", async () => {
  const h = harness(["retry"]);
  h.edit();
  assert.equal(await h.s.leave(), "unsaved");
  assert.equal(h.calls.length, 1);
  await h.clock.advance(60_000);
  assert.equal(h.calls.length, 1, "no retry after leaving");
  assert.equal(h.clock.pending, 0);

  const ok = harness([]);
  ok.edit();
  assert.equal(await ok.s.leave(), "clean");
  const refused = harness(["refused"]);
  refused.edit();
  await refused.clock.advance(AUTOSAVE_DELAY_MS);
  assert.equal(await refused.s.leave(), "unsaved");
  assert.equal(refused.calls.length, 1, "a refusal not edited since is not resent on leaving");
});

test("scheduler: a flush with nothing pending after a failure returns to idle", async () => {
  const h = harness(["refused"]);
  h.edit();
  await h.clock.advance(AUTOSAVE_DELAY_MS);
  assert.equal(h.s.phase, "failed");
  h.undo();
  await h.s.flush(true);
  assert.equal(h.s.phase, "idle");
  assert.equal(h.calls.length, 1);
});
