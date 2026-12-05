#!/bin/sh
set -e

# Paths are overridable only so webui/docker-entrypoint.test.sh can run this
# script against a temp directory; the image uses the defaults.
template="${BOSUN_NGINX_TEMPLATE:-/etc/nginx/templates/default.conf.template}"
conf_dir="${BOSUN_NGINX_CONF_DIR:-/etc/nginx/conf.d}"
html_dir="${BOSUN_HTML_DIR:-/usr/share/nginx/html}"

# Default API URL (exported so envsubst sees it)
export BOSUN_API_URL="${BOSUN_API_URL:-http://bosun:9090}"

# Render nginx config from immutable template so restarts remain idempotent.
# shellcheck disable=SC2016
envsubst '${BOSUN_API_URL}' < "${template}" > "${conf_dir}/default.conf"

# Attach BOSUN_BEARER_TOKEN server-side rather than exposing the privileged
# control token over unauthenticated GET /config.js. The map hands nginx the
# token only for requests carrying X-Bosun-Request: 1, a header the WebUI's own
# client sets and a cross-site page cannot send without a CORS preflight, so a
# forged form POST reaches the daemon without the token and gets 401. Requests
# without the header keep whatever Authorization the client sent itself.
auth_map="${conf_dir}/auth-map.inc"
if [ -n "${BOSUN_BEARER_TOKEN:-}" ]; then
    # The token lands inside a quoted nginx string, where $ starts a variable
    # and " or \ break quoting, so allow only RFC 6750 token68 characters.
    # This also refuses newlines and carriage returns. The set is spelled out
    # because bracket ranges such as A-Z follow the locale in some shells.
    case "${BOSUN_BEARER_TOKEN}" in
        *[!ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._~+/=-]*)
            echo "error: BOSUN_BEARER_TOKEN may contain only letters, digits and . _ ~ + / = - (no spaces, quotes, backslashes, \$ or newlines)" >&2
            exit 1
            ;;
    esac
    auth_value="\"Bearer ${BOSUN_BEARER_TOKEN}\""
else
    auth_value='$http_authorization'
fi
{
    printf 'map $http_x_bosun_request $bosun_upstream_authorization {\n'
    printf '    default $http_authorization;\n'
    printf '    "1" %s;\n' "${auth_value}"
    printf '}\n'
} > "${auth_map}"

# Keep runtime config.js present for frontend boot without leaking bearer tokens.
cat > "${html_dir}/config.js" << 'CONFIG'
window.BOSUN_CONFIG = {};
CONFIG

# Execute the main command
exec "$@"
