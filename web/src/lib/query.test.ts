import { afterEach, describe, expect, it, vi } from "vitest";
import { createRoot } from "solid-js";
import { queryClient, useQuery } from "./query";

async function flush() {
  await Promise.resolve();
  await Promise.resolve();
  await new Promise((r) => setTimeout(r, 0));
}

afterEach(() => {
  queryClient.clear();
});

describe("queryClient & useQuery", () => {
  it("matches invalidation prefixes by tuple elements, not raw JSON substrings", async () => {
    const providerFn = vi.fn(async () => "single");
    const providersFn = vi.fn(async () => "plural");
    const childFn = vi.fn(async () => "child");

    const dispose = createRoot((d) => {
      useQuery({ queryKey: () => ["provider"], queryFn: providerFn });
      useQuery({ queryKey: () => ["providers"], queryFn: providersFn });
      useQuery({ queryKey: () => ["providers", "aliyun"], queryFn: childFn });
      return d;
    });

    await flush();
    expect(providerFn).toHaveBeenCalledTimes(1);
    expect(providersFn).toHaveBeenCalledTimes(1);
    expect(childFn).toHaveBeenCalledTimes(1);

    queryClient.invalidateQueries({ queryKey: ["provider"] });
    await flush();
    expect(providerFn).toHaveBeenCalledTimes(2);
    expect(providersFn).toHaveBeenCalledTimes(1);
    expect(childFn).toHaveBeenCalledTimes(1);

    queryClient.invalidateQueries({ queryKey: ["providers"] });
    await flush();
    expect(providerFn).toHaveBeenCalledTimes(2);
    expect(providersFn).toHaveBeenCalledTimes(2);
    expect(childFn).toHaveBeenCalledTimes(2);

    dispose();
  });

  it("deduplicates concurrent in-flight fetches and notifies peer subscribers", async () => {
    let resolveFetch!: (value: string) => void;
    const fn = vi.fn(
      () =>
        new Promise<string>((res) => {
          resolveFetch = res;
        }),
    );

    let q1!: ReturnType<typeof useQuery<string>>;
    let q2!: ReturnType<typeof useQuery<string>>;

    const dispose = createRoot((d) => {
      q1 = useQuery({ queryKey: () => ["shared"], queryFn: fn });
      q2 = useQuery({ queryKey: () => ["shared"], queryFn: fn });
      return d;
    });

    await flush();
    expect(fn).toHaveBeenCalledTimes(1);

    resolveFetch("fresh-value");
    await flush();

    expect(q1.data()).toBe("fresh-value");
    expect(q2.data()).toBe("fresh-value");
    dispose();
  });

  it("removeQueries clears data without triggering an unintended refetch", async () => {
    const fn = vi.fn(async () => ({ ok: true }));
    let q!: ReturnType<typeof useQuery<{ ok: boolean }>>;

    const dispose = createRoot((d) => {
      q = useQuery({ queryKey: () => ["keys"], queryFn: fn });
      return d;
    });

    await flush();
    expect(q.data()).toEqual({ ok: true });
    expect(fn).toHaveBeenCalledTimes(1);

    queryClient.removeQueries({ predicate: (key) => key[0] !== "session" });
    await flush();

    expect(q.data()).toBeUndefined();
    expect(fn).toHaveBeenCalledTimes(1);
    dispose();
  });

  it("preserves stale data across unmount + invalidateQueries and revalidates on remount", async () => {
    let version = 1;
    const fn = vi.fn(async () => `v${version}`);
    let q1!: ReturnType<typeof useQuery<string>>;

    const dispose1 = createRoot((d) => {
      q1 = useQuery({ queryKey: () => ["providers"], queryFn: fn });
      return d;
    });

    await flush();
    expect(q1.data()).toBe("v1");
    dispose1();

    version = 2;
    queryClient.invalidateQueries({ queryKey: ["providers"] });
    expect(queryClient.getQueryData<string>(["providers"])).toBe("v1");

    let q2!: ReturnType<typeof useQuery<string>>;
    const dispose2 = createRoot((d) => {
      q2 = useQuery({ queryKey: () => ["providers"], queryFn: fn });
      return d;
    });

    // Immediately serves stale data (no loading flash), then refreshes in background.
    expect(q2.data()).toBe("v1");
    expect(q2.isLoading()).toBe(false);
    await flush();
    expect(q2.data()).toBe("v2");
    dispose2();
  });
});
