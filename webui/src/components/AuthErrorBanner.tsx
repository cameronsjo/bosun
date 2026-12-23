interface AuthErrorBannerProps {
  status: number;
  lastUpdated: Date | null;
  onRetry?: () => void;
}

export function AuthErrorBanner({ status, lastUpdated, onRetry }: AuthErrorBannerProps): React.ReactElement {
  return (
    <div className="alert-banner relative" role="alert">
      <div className="max-w-7xl mx-auto px-6 flex items-center justify-between w-full">
        <div>
          <span className="font-mono text-sm font-semibold uppercase tracking-wide">
            Authentication Required
          </span>
          <span className="ml-3 font-mono text-xs opacity-75">
            Request refused (HTTP {status}). Check BOSUN_BEARER_TOKEN on the WebUI container.
            {lastUpdated && ` Last update: ${lastUpdated.toLocaleTimeString()}`}
          </span>
        </div>

        {onRetry && (
          <button
            onClick={onRetry}
            className="px-4 py-1.5 font-mono text-xs font-semibold uppercase tracking-wide bg-white/10 hover:bg-white/20 rounded transition-colors"
          >
            Retry
          </button>
        )}
      </div>
    </div>
  );
}
