// API Types
export interface APIStatus {
  health: string;
  state: string;
  uptime: string;
  uptime_seconds: number;
  last_reconcile?: string;
  last_error?: string;
  next_poll?: string;
  poll_interval?: number;
}

export interface Container {
  id: string;
  name: string;
  image: string;
  state: string;
  status: string;
  health?: string;
  created: string;
  ports?: string[];
}

export interface ContainerSummary {
  total: number;
  running: number;
  stopped: number;
  unhealthy: number;
}

export interface ContainersResponse {
  containers: Container[];
  summary: ContainerSummary;
}

export interface LogsResponse {
  container: string;
  lines: number;
  logs: string;
}

export interface TriggerResponse {
  status: string;
  message: string;
}

export interface RestartResponse {
  status: string;
  container: string;
  message: string;
}

// API Error type
export class APIError extends Error {
  constructor(
    message: string,
    public status: number,
    public isAuthError: boolean = false
  ) {
    super(message);
    this.name = 'APIError';
  }
}

// API fetch wrapper. The browser never holds the control token: the nginx
// proxy (or the Vite dev proxy) attaches it, and only to requests carrying
// X-Bosun-Request, a custom header a cross-site page cannot send without a
// CORS preflight. Every API call must go through here to keep that header.
async function apiFetch<T>(path: string, options: RequestInit = {}): Promise<T> {
  const headers: HeadersInit = {
    'Content-Type': 'application/json',
    ...options.headers,
    'X-Bosun-Request': '1',
  };

  const response = await fetch(path, {
    ...options,
    headers,
  });

  if (!response.ok) {
    const isAuthError = response.status === 401 || response.status === 403;
    const message = await response.text().catch(() => response.statusText);
    throw new APIError(message, response.status, isAuthError);
  }

  return response.json();
}

// API client
export const api = {
  // Get daemon status
  async getStatus(signal?: AbortSignal): Promise<APIStatus> {
    return apiFetch<APIStatus>('/api/status', { signal });
  },

  // Get all containers
  async getContainers(signal?: AbortSignal): Promise<ContainersResponse> {
    return apiFetch<ContainersResponse>('/api/containers', { signal });
  },

  // Get container logs
  async getContainerLogs(
    containerId: string,
    lines: number = 100,
    signal?: AbortSignal
  ): Promise<LogsResponse> {
    return apiFetch<LogsResponse>(`/api/containers/${containerId}/logs?lines=${lines}`, { signal });
  },

  // Restart a container
  async restartContainer(containerId: string): Promise<RestartResponse> {
    return apiFetch<RestartResponse>(`/api/containers/${containerId}/restart`, {
      method: 'POST',
    });
  },

  // Trigger reconciliation
  async trigger(source: string = 'webui'): Promise<TriggerResponse> {
    return apiFetch<TriggerResponse>('/api/trigger', {
      method: 'POST',
      body: JSON.stringify({ source }),
    });
  },
};
