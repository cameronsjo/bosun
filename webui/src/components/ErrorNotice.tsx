import type { APIError } from '../lib/api';

function describe(error: APIError): string {
  if (error.isAuthError) return `Authentication required (HTTP ${error.status})`;
  // A proxy in front of the daemon answers with an HTML error page.
  const message = error.message.trim();
  if (!message || message.startsWith('<')) return `Request failed (HTTP ${error.status})`;
  return message;
}

interface ErrorNoticeProps {
  error: APIError;
  /** What could not be loaded, e.g. "Fleet unavailable". */
  title: string;
  /** When the data still on screen was loaded; null when there is none. */
  lastUpdated: Date | null;
}

export function ErrorNotice({ error, title, lastUpdated }: ErrorNoticeProps): React.ReactElement {
  return (
    <div
      role="alert"
      className="maritime-card p-5"
      style={{
        borderColor: 'var(--color-danger)',
        background: 'var(--color-danger-bg)'
      }}
    >
      <p
        className="font-mono text-sm font-semibold uppercase tracking-wide"
        style={{ color: 'var(--color-danger)' }}
      >
        {title}
      </p>
      <p
        className="mt-2 font-mono text-sm"
        style={{ color: 'var(--color-text-primary)' }}
      >
        {describe(error)}
      </p>
      {lastUpdated && (
        <p
          className="mt-1 font-mono text-xs"
          style={{ color: 'var(--color-text-secondary)' }}
        >
          Showing data from {lastUpdated.toLocaleTimeString()}
        </p>
      )}
    </div>
  );
}
