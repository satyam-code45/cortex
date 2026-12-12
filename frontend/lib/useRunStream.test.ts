// @vitest-environment jsdom
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { useRunStream } from "./useRunStream";

class FakeSource {
  static all: FakeSource[] = [];
  listeners = new Map<string, (e: MessageEvent<string>) => void>();
  onopen: (() => void) | null = null;
  closed = false;
  constructor(public url: string) {
    FakeSource.all.push(this);
  }
  addEventListener(type: string, fn: (e: MessageEvent<string>) => void) {
    this.listeners.set(type, fn);
  }
  close() {
    this.closed = true;
  }
  emit(type: string, seq: number, data: unknown = {}) {
    act(() => this.listeners.get(type)?.({ lastEventId: String(seq), data: JSON.stringify(data) } as MessageEvent<string>));
  }
}

const latest = () => FakeSource.all[FakeSource.all.length - 1]!;

beforeEach(() => {
  FakeSource.all = [];
  vi.stubGlobal("EventSource", FakeSource);
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("a reopened stream replays from the start without duplicating events", () => {
  const { result } = renderHook(() => useRunStream("run-1"));
  latest().emit("run_started", 1);
  latest().emit("llm_call", 2);
  expect(result.current.events.map((e) => e.seq)).toEqual([1, 2]);

  act(() => result.current.reopen());
  expect(FakeSource.all).toHaveLength(2);
  latest().emit("run_started", 1);
  latest().emit("llm_call", 2);
  latest().emit("llm_call", 3);
  expect(result.current.events.map((e) => e.seq)).toEqual([1, 2, 3]);
});

test("switching runs starts from an empty transcript and accepts seq 1 again", () => {
  const { result, rerender } = renderHook(({ id }) => useRunStream(id), { initialProps: { id: "run-1" } });
  latest().emit("run_started", 1);
  expect(result.current.events).toHaveLength(1);

  rerender({ id: "run-2" });
  expect(result.current.events).toHaveLength(0);
  latest().emit("run_started", 1);
  expect(result.current.events.map((e) => e.seq)).toEqual([1]);
});
