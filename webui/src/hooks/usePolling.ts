import { useState, useEffect, useCallback, useRef } from 'react';
import { APIError } from '../lib/api';

// Longer than the nginx proxy's own limits (30s connect plus 60s read), so it
// only fires when no response, not even a gateway error, is coming back.
const REQUEST_TIMEOUT_MS = 95_000;

interface UsePollingOptions<T> {
  fetcher: (signal: AbortSignal) => Promise<T>;
  interval?: number; // milliseconds between one poll finishing and the next starting
  enabled?: boolean;
}

interface UsePollingResult<T> {
  data: T | null;
  error: APIError | null;
  isLoading: boolean;
  isOffline: boolean;
  lastUpdated: Date | null;
  refetch: () => Promise<void>;
}

export function usePolling<T>({
  fetcher,
  interval = 5000,
  enabled = true,
}: UsePollingOptions<T>): UsePollingResult<T> {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<APIError | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [lastUpdated, setLastUpdated] = useState<Date | null>(null);

  const fetcherRef = useRef(fetcher);

  useEffect(() => {
    fetcherRef.current = fetcher;
  }, [fetcher]);

  const pollRef = useRef<() => Promise<void>>(async () => {});

  const fetchData = useCallback(async (signal: AbortSignal) => {
    // The next poll waits for this one, so a request that never settles would
    // stop polling for good. Unlike an abort of signal, this is an error.
    const timeout = new AbortController();
    const timeoutId = setTimeout(() => timeout.abort(new Error('Request timed out')), REQUEST_TIMEOUT_MS);
    try {
      const result = await fetcherRef.current(AbortSignal.any([signal, timeout.signal]));
      if (signal.aborted) return;
      setData(result);
      setError(null);
      setLastUpdated(new Date());
    } catch (err) {
      if (signal.aborted) return;
      if (err instanceof APIError) {
        setError(err);
      } else {
        setError(new APIError(String(err), 0));
      }
    } finally {
      clearTimeout(timeoutId);
    }
    setIsLoading(false);
  }, []);

  useEffect(() => {
    if (!enabled) return;

    let controller = new AbortController();
    let timeoutId: ReturnType<typeof setTimeout> | undefined;

    // Schedule the next poll only after this one finishes, so a slow daemon
    // never has more than one request from this hook in flight. A manual
    // refetch replaces the request in flight: that one may predate the action
    // the caller wants to see the result of.
    const poll = async (): Promise<void> => {
      controller.abort();
      clearTimeout(timeoutId);
      const current = new AbortController();
      controller = current;
      await fetchData(current.signal);
      if (!current.signal.aborted) {
        timeoutId = setTimeout(poll, interval);
      }
    };

    pollRef.current = poll;
    poll();

    return () => {
      pollRef.current = async () => {};
      controller.abort();
      clearTimeout(timeoutId);
    };
  }, [enabled, interval, fetchData]);

  const refetch = useCallback(() => pollRef.current(), []);

  const isOffline = error !== null && !error.isAuthError;

  return {
    data,
    error,
    isLoading,
    isOffline,
    lastUpdated,
    refetch,
  };
}
