// The server's clock (验收标准_阶段11_界面.md 十 15): business times (occurred_at) come from the server, not from the
// browser's clock, which the API refuses more than five minutes ahead. The offset is set from /v1/me's server_time.

let offsetMs = 0;

/** Records the server's time as read at the local moment `localMs`. */
export function syncServerClock(serverTime: string, localMs: number = Date.now()): void {
  const server = Date.parse(serverTime);
  if (!Number.isNaN(server)) offsetMs = server - localMs;
}

/** The server's time now, in RFC 3339. */
export function serverNow(localMs: number = Date.now()): string {
  return new Date(localMs + offsetMs).toISOString();
}

export function serverOffsetMs(): number {
  return offsetMs;
}
