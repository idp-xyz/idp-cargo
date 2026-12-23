// GET /ui-config (V2.178): how this server lets the UI sign in. Read without a token.

export interface OIDCConfig {
  issuer: string;
  client_id: string;
  audience: string;
  scopes: string[];
}

export interface UIConfig {
  oidc: OIDCConfig | null;
  dev_login: boolean;
  api_version: string;
}

export async function fetchUIConfig(signal?: AbortSignal): Promise<UIConfig> {
  const res = await fetch('/ui-config', { headers: { Accept: 'application/json' }, signal });
  if (!res.ok) throw new Error(`/ui-config: ${res.status}`);
  return (await res.json()) as UIConfig;
}

/** /ui-config as a query: read once per tab. */
export const uiConfigQuery = { queryKey: ['ui-config'], queryFn: ({ signal }: { signal: AbortSignal }) => fetchUIConfig(signal), staleTime: Infinity };
