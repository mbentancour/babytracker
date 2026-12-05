import { describe, it, expect, vi, afterEach } from "vitest";
import { renderHook, act, waitFor, cleanup } from "@testing-library/react";
import { useBabyData } from "./useBabyData";
import { api } from "../api";

// In demo mode the server only says that it is one. Everything shown comes
// from the built-in sample data, and no other request is made.
vi.mock("../api", () => ({
  api: { getConfig: vi.fn() },
  getAccessToken: vi.fn(),
  refreshAccessToken: vi.fn(),
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  localStorage.clear();
});

const GROWTH_LISTS = ["weights", "heights", "headCircumferences"];

async function demo() {
  api.getConfig.mockResolvedValue({ demo_mode: true });
  const hook = renderHook(() => useBabyData());
  await waitFor(() => expect(hook.result.current.loading).toBe(false));
  return hook;
}

describe("demo mode", () => {
  it("hands out the first child's growth measurements, head circumference among them", async () => {
    const { result } = await demo();
    expect(result.current.child.first_name).toBe("Emma");
    for (const list of GROWTH_LISTS) {
      expect(result.current[list].length, list).toBeGreaterThan(0);
      expect(result.current[list].every((entry) => entry.child === 1), list).toBe(true);
    }
  });

  it("changes every growth measurement with the child", async () => {
    const { result } = await demo();
    act(() => result.current.selectChild(2));
    expect(result.current.child.first_name).toBe("Liam");
    for (const list of GROWTH_LISTS) {
      expect(result.current[list].length, list).toBeGreaterThan(0);
      expect(result.current[list].every((entry) => entry.child === 2), list).toBe(true);
    }
  });
});
