#!/bin/sh
# Smoke test for docker-entrypoint.sh without Docker or nginx: runs the
# entrypoint against a temp directory and checks token validation and the
# rendered auth map. Run from anywhere: sh webui/docker-entrypoint.test.sh
set -u

here=$(cd "$(dirname "$0")" && pwd)
entrypoint="${here}/docker-entrypoint.sh"
work=$(mktemp -d)
trap 'rm -rf "${work}"' EXIT INT TERM

# The image installs gettext's envsubst; a stub that renders only
# ${BOSUN_API_URL}, as the entrypoint asks, is enough here.
mkdir -p "${work}/bin"
cat > "${work}/bin/envsubst" << 'STUB'
#!/bin/sh
sed "s|\${BOSUN_API_URL}|${BOSUN_API_URL}|g"
STUB
chmod +x "${work}/bin/envsubst"

fails=0
fail() {
    echo "FAIL: $*" >&2
    fails=$((fails + 1))
}

# run_entrypoint <case-dir> [token]: runs the entrypoint with the token set
# (or unset when omitted) and returns its exit status.
run_entrypoint() {
    dir="${work}/$1"
    mkdir -p "${dir}/conf.d" "${dir}/html"
    if [ $# -ge 2 ]; then
        BOSUN_BEARER_TOKEN="$2"
        export BOSUN_BEARER_TOKEN
    else
        unset BOSUN_BEARER_TOKEN
    fi
    PATH="${work}/bin:${PATH}" \
        BOSUN_NGINX_TEMPLATE="${here}/nginx.conf" \
        BOSUN_NGINX_CONF_DIR="${dir}/conf.d" \
        BOSUN_HTML_DIR="${dir}/html" \
        sh "${entrypoint}" true 2> "${dir}/stderr"
}

expect_accepted() {
    name=$1
    shift
    if ! run_entrypoint "$name" "$@"; then
        fail "${name}: entrypoint exited non-zero: $(cat "${work}/${name}/stderr")"
        return 1
    fi
    if grep -q 'bearerToken\|Bearer' "${work}/${name}/html/config.js"; then
        fail "${name}: config.js carries a token"
    fi
    if ! grep -q 'proxy_pass http://bosun:9090;' "${work}/${name}/conf.d/default.conf"; then
        fail "${name}: default.conf missing rendered proxy_pass"
    fi
    if ! grep -q 'proxy_set_header Authorization \$bosun_upstream_authorization;' "${work}/${name}/conf.d/default.conf"; then
        fail "${name}: default.conf does not use the auth map variable"
    fi
}

expect_refused() {
    name=$1
    shift
    if run_entrypoint "$name" "$@"; then
        fail "${name}: entrypoint accepted a token it should refuse"
    elif ! grep -q 'BOSUN_BEARER_TOKEN may contain only' "${work}/${name}/stderr"; then
        fail "${name}: missing charset error on stderr"
    fi
    if [ -s "${work}/${name}/conf.d/auth-map.inc" ]; then
        fail "${name}: auth map written for a refused token"
    fi
}

# A plain token is accepted and attached only for X-Bosun-Request: 1.
expect_accepted plain 'abc'
map="${work}/plain/conf.d/auth-map.inc"
expected='map $http_x_bosun_request $bosun_upstream_authorization {
    default $http_authorization;
    "1" "Bearer abc";
}'
[ "$(cat "${map}")" = "${expected}" ] || fail "plain: unexpected auth map: $(cat "${map}")"

# Every allowed punctuation character passes through unchanged.
expect_accepted charset 'Ab0._~+/=-'
grep -q '"1" "Bearer Ab0._~+/=-";' "${work}/charset/conf.d/auth-map.inc" ||
    fail "charset: token not rendered verbatim"

# No token: the map forwards only the client's own Authorization header.
expect_accepted unset
grep -q 'Bearer' "${work}/unset/conf.d/auth-map.inc" && fail "unset: map carries a token"
grep -q '"1" \$http_authorization;' "${work}/unset/conf.d/auth-map.inc" ||
    fail "unset: map does not pass the client header through"

# Characters nginx would interpret, or that break the quoted value, are refused.
expect_refused dollar 'a$b'
expect_refused dollar-var 'x$host'
expect_refused newline 'abc
def'
expect_refused trailing-newline "$(printf 'abc\nX')"
expect_refused carriage-return "$(printf 'abc\rdef')"
expect_refused quote 'a"b'
expect_refused backslash 'a\b'
expect_refused space 'a b'
expect_refused semicolon 'a;b'
expect_refused brace 'a}b'

if [ "${fails}" -ne 0 ]; then
    echo "${fails} check(s) failed" >&2
    exit 1
fi
echo "docker-entrypoint.sh smoke test passed"
