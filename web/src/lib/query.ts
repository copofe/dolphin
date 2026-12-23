import { createEffect, createSignal, onCleanup, type Accessor } from "solid-js";

export type QueryKey = readonly (string | number | boolean | null | undefined)[];

type CacheEvent = "data" | "invalidate" | "remove";

interface CacheEntry {
  key: QueryKey;
  data: unknown;
  inFlight: Promise<unknown> | null;
  listeners: Set<(ev: CacheEvent) => void>;
}

function serializeKey(key: QueryKey): string {
  return JSON.stringify(key);
}

function keyHasPrefix(key: QueryKey, prefix: QueryKey): boolean {
  if (prefix.length > key.length) return false;
  for (let i = 0; i < prefix.length; i++) {
    if (key[i] !== prefix[i]) return false;
  }
  return true;
}

const store = new Map<string, CacheEntry>();

function getOrCreate(key: QueryKey, serialized = serializeKey(key)): CacheEntry {
  let entry = store.get(serialized);
  if (!entry) {
    entry = { key: [...key], data: undefined, inFlight: null, listeners: new Set() };
    store.set(serialized, entry);
  }
  return entry;
}

function emit(entry: CacheEntry, ev: CacheEvent) {
  for (const fn of [...entry.listeners]) fn(ev);
}

export const queryClient = {
  getQueryData<T>(key: QueryKey): T | undefined {
    return store.get(serializeKey(key))?.data as T | undefined;
  },

  setQueryData<T>(key: QueryKey, updater: T | ((prev: T | undefined) => T)) {
    const entry = getOrCreate(key);
    entry.data =
      typeof updater === "function"
        ? (updater as (prev: T | undefined) => T)(entry.data as T | undefined)
        : updater;
    emit(entry, "data");
  },

  invalidateQueries(filter?: { queryKey?: QueryKey }) {
    const prefix = filter?.queryKey;
    for (const entry of [...store.values()]) {
      if (!prefix || keyHasPrefix(entry.key, prefix)) {
        entry.inFlight = null;
        if (entry.listeners.size > 0) {
          emit(entry, "invalidate");
        }
      }
    }
  },

  removeQueries(opts?: { predicate?: (key: QueryKey) => boolean }) {
    for (const [k, entry] of [...store.entries()]) {
      if (!opts?.predicate || opts.predicate(entry.key)) {
        entry.data = undefined;
        entry.inFlight = null;
        if (entry.listeners.size === 0) {
          store.delete(k);
        } else {
          emit(entry, "remove");
        }
      }
    }
  },

  /** Subscribe to invalidation events matching `key` (returns unsubscribe fn). */
  subscribeInvalidation(key: QueryKey, onInvalidate: () => void): () => void {
    const serialized = serializeKey(key);
    const entry = getOrCreate(key, serialized);
    const listener = (ev: CacheEvent) => {
      if (ev === "invalidate" || ev === "remove") {
        onInvalidate();
      }
    };
    entry.listeners.add(listener);
    return () => {
      entry.listeners.delete(listener);
    };
  },

  /** Reset entire cache (intended for unit tests). */
  clear() {
    store.clear();
  },
};

export interface UseQueryOptions<T> {
  queryKey: () => QueryKey;
  queryFn: () => Promise<T>;
  enabled?: () => boolean;
  refetchInterval?: () => number | false;
}

export interface UseQueryResult<T> {
  data: Accessor<T | undefined>;
  error: Accessor<unknown>;
  isLoading: Accessor<boolean>;
  isPending: Accessor<boolean>;
  isFetching: Accessor<boolean>;
  isError: Accessor<boolean>;
  isSuccess: Accessor<boolean>;
  refetch: () => Promise<T | undefined>;
}

export function useQuery<T>(options: UseQueryOptions<T>): UseQueryResult<T> {
  const initial = queryClient.getQueryData<T>(options.queryKey());
  const [data, setData] = createSignal<T | undefined>(initial as Exclude<T, Function> | undefined);
  const [error, setError] = createSignal<unknown>(undefined);
  const [isFetching, setIsFetching] = createSignal<boolean>(false);
  const [isLoading, setIsLoading] = createSignal<boolean>(initial === undefined);

  let activeRun = 0;

  async function runFetch(key: QueryKey, force = false): Promise<T | undefined> {
    if (options.enabled && !options.enabled()) return data();
    const runId = ++activeRun;
    const serialized = serializeKey(key);
    const entry = getOrCreate(key, serialized);
    setIsFetching(true);
    setError(undefined);
    try {
      let promise = !force ? (entry.inFlight as Promise<T> | null) : null;
      if (!promise) {
        const p = Promise.resolve().then(() => options.queryFn());
        entry.inFlight = p;
        promise = p;
        p.then(
          (res) => {
            if (entry.inFlight === p) {
              entry.inFlight = null;
              entry.data = res;
              emit(entry, "data");
            }
          },
          () => {
            if (entry.inFlight === p) {
              entry.inFlight = null;
            }
          },
        );
      }
      const result = await promise;
      if (runId !== activeRun) return result;
      setData(() => result);
      setIsLoading(false);
      return result;
    } catch (err) {
      if (runId !== activeRun) return undefined;
      setError(() => err);
      setIsLoading(false);
      return undefined;
    } finally {
      if (runId === activeRun) setIsFetching(false);
    }
  }

  createEffect(
    () => [serializeKey(options.queryKey()), options.enabled ? options.enabled() : true] as const,
    ([serialized, enabled]) => {
      const key = JSON.parse(serialized) as QueryKey;
      const entry = getOrCreate(key, serialized);
      const cached = entry.data as T | undefined;
      setData(() => cached);
      setIsLoading(cached === undefined && enabled);

      const onCacheEvent = (ev: CacheEvent) => {
        if (ev === "data") {
          const next = store.get(serialized)?.data as T | undefined;
          setData(() => next);
          if (next !== undefined) setIsLoading(false);
          return;
        }
        if (ev === "remove") {
          activeRun++;
          setData(() => undefined);
          setIsLoading(false);
          setIsFetching(false);
          return;
        }
        if (ev === "invalidate" && enabled) {
          void runFetch(key, true);
        }
      };
      entry.listeners.add(onCacheEvent);
      if (enabled) void runFetch(key);

      return () => {
        entry.listeners.delete(onCacheEvent);
      };
    },
  );

  if (options.refetchInterval) {
    createEffect(
      () => [options.refetchInterval?.(), options.enabled ? options.enabled() : true] as const,
      ([ms, enabled]) => {
        if (!ms || !enabled || typeof window === "undefined") return;
        const timer = window.setInterval(() => {
          void runFetch(options.queryKey(), true);
        }, ms);
        return () => window.clearInterval(timer);
      },
    );
  }

  onCleanup(() => {
    activeRun++;
  });

  return {
    data,
    error,
    isLoading,
    isPending: isLoading,
    isFetching,
    isError: () => error() !== undefined,
    isSuccess: () => !isLoading() && error() === undefined && data() !== undefined,
    refetch: () => runFetch(options.queryKey(), true),
  };
}
