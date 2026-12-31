import { useCallback, useEffect, useRef, useState } from "react";
import { api, ApiError, type SessionState } from "./api";

export type Connection = "connecting" | "live" | "polling" | "offline";

type Options = {
  /** How long a WebSocket may take to open before falling back. */
  openTimeoutMs?: number;
  /** While polling, how often to try the WebSocket again. */
  retryWsMs?: number;
  /** Test hook: build the WebSocket. */
  makeSocket?: (url: string) => WebSocket;
};

/**
 * Keeps a session's state live. A WebSocket is the main channel; when it
 * can't open or keeps dropping, long-polling takes over, and the WebSocket is
 * retried in the background. Every message carries the full state with a
 * version, so whichever channel delivers, the newest version wins and nothing
 * needs replaying after a reconnect.
 */
export function useLiveSession(code: string, opts: Options = {}) {
  const { openTimeoutMs = 4000, retryWsMs = 30000, makeSocket = (url) => new WebSocket(url) } = opts;
  const [state, setState] = useState<SessionState | null>(null);
  const [connection, setConnection] = useState<Connection>("connecting");
  const [notFound, setNotFound] = useState(false);
  const versionRef = useRef(-1);
  const makeSocketRef = useRef(makeSocket);

  /** Applies a state if it is newer than the one shown. */
  const apply = useCallback((next: SessionState) => {
    if (next.version >= versionRef.current) {
      versionRef.current = next.version;
      setState(next);
    }
  }, []);

  useEffect(() => {
    let stopped = false;
    let ws: WebSocket | null = null;
    let pollAbort: AbortController | null = null;
    let polling = false;
    let wsFailures = 0;
    const timers = new Set<ReturnType<typeof setTimeout>>();
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null;

    const later = (fn: () => void, ms: number) => {
      const t = setTimeout(() => {
        timers.delete(t);
        fn();
      }, ms);
      timers.add(t);
      return t;
    };

    const fail = (e: unknown) => {
      if (e instanceof ApiError && e.status === 404) {
        setNotFound(true);
        stopped = true;
        ws?.close();
        pollAbort?.abort();
        return true;
      }
      return false;
    };

    const startPolling = async () => {
      if (polling || stopped) return;
      polling = true;
      setConnection("polling");
      let backoff = 1000;
      while (polling && !stopped) {
        pollAbort = new AbortController();
        try {
          apply(await api.poll(code, versionRef.current, pollAbort.signal));
          backoff = 1000;
          setConnection((c) => (c === "live" ? c : "polling"));
        } catch (e) {
          if (stopped || !polling) return;
          if (fail(e)) return;
          setConnection("offline");
          await new Promise((r) => later(() => r(null), backoff));
          backoff = Math.min(backoff * 2, 15000);
        }
      }
    };

    const stopPolling = () => {
      polling = false;
      pollAbort?.abort();
    };

    /** Schedules the next WebSocket attempt, replacing any pending one. */
    const reconnectIn = (ms: number) => {
      if (reconnectTimer) {
        clearTimeout(reconnectTimer);
        timers.delete(reconnectTimer);
      }
      reconnectTimer = later(() => {
        reconnectTimer = null;
        connectWs();
      }, ms);
    };

    const connectWs = () => {
      // Only one socket at a time: a pending or open one wins.
      if (stopped || ws) return;
      const proto = location.protocol === "https:" ? "wss:" : "ws:";
      let opened = false;
      let socket: WebSocket;
      try {
        socket = makeSocketRef.current(`${proto}//${location.host}/api/sessions/${encodeURIComponent(code)}/ws`);
      } catch {
        wsFailures++;
        startPolling();
        reconnectIn(retryWsMs);
        return;
      }
      ws = socket;

      later(() => {
        if (!opened && ws === socket) socket.close();
      }, openTimeoutMs);

      socket.onopen = () => {
        opened = true;
        wsFailures = 0;
        stopPolling();
        setConnection("live");
      };
      socket.onmessage = (ev) => {
        try {
          const msg = JSON.parse(ev.data as string);
          if (msg.type === "state") apply(msg.state as SessionState);
        } catch {
          // Ignore malformed frames; the next one carries the full state.
        }
      };
      socket.onclose = (ev) => {
        if (ws !== socket || stopped) return;
        ws = null;
        if (ev.code === 1008) {
          // Policy violation: the session ended.
          setNotFound(true);
          return;
        }
        wsFailures++;
        if (!opened || wsFailures >= 2) {
          // The WebSocket doesn't work here (proxy, captive network): poll,
          // and try the WebSocket again later.
          startPolling();
          reconnectIn(retryWsMs);
        } else {
          // A drop on a working connection: reconnect quickly.
          setConnection("connecting");
          reconnectIn(1000);
        }
      };
    };

    // Load the state once over HTTP so the screen fills even before a channel opens.
    api.session(code).then(apply, (e) => {
      if (!fail(e)) setConnection("offline");
    });
    connectWs();

    // Phones suspend tabs: resync when the page becomes visible again.
    const onVisible = () => {
      if (document.visibilityState === "visible" && !stopped) {
        api.session(code).then(apply, fail);
        if (!ws && !polling) {
          // Connect now instead of waiting for the scheduled retry.
          if (reconnectTimer) {
            clearTimeout(reconnectTimer);
            timers.delete(reconnectTimer);
            reconnectTimer = null;
          }
          connectWs();
        }
      }
    };
    document.addEventListener("visibilitychange", onVisible);

    return () => {
      stopped = true;
      stopPolling();
      ws?.close();
      timers.forEach(clearTimeout);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [code, apply, openTimeoutMs, retryWsMs]);

  return { state, connection, notFound, apply };
}
