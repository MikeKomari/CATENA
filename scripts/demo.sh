#!/usr/bin/env bash
# Creates a demo app, sends events with the SDK example, and verifies the chain.
# Needs the stack from `make up` and Node.js 20+.
set -euo pipefail
cd "$(dirname "$0")/.."
set -a; source .env; set +a
WEB="${PUBLIC_WEB_ORIGIN:-http://localhost:3000}"
[[ -n "${DEV_SESSION_TOKEN:-}" ]] || { echo "demo needs DEV_SESSION_TOKEN in .env (development only)" >&2; exit 1; }

# json <path>: read JSON on stdin, print the value at a dotted path.
json() { node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{const v=process.argv[1].split(".").reduce((o,k)=>o?.[k],JSON.parse(s));console.log(typeof v==="object"?JSON.stringify(v):v)})' "$1"; }
# The dashboard proxy signs requests in as the dev user; the Origin header passes the CSRF check.
call() { curl -fsS -H "Origin: $WEB" -H "Content-Type: application/json" "$@"; }

name="Demo $(date +%H%M%S)"
created=$(call -X POST "$WEB/v1/apps" -d "{\"name\":\"$name\",\"environment\":{\"name\":\"staging\",\"kind\":\"test\"}}")
env_id=$(json environment.id <<<"$created")
key=$(json key.key <<<"$created")
echo "Created app \"$name\", environment staging ($env_id). Key ${key:0:13}… (shown once, not stored)"

if [[ ! -f sdk/ts/dist/index.js ]]; then
  (cd sdk/ts && npm ci --no-audit --no-fund --silent && npm run build --silent)
fi
(cd examples/node-sample && npm install --no-audit --no-fund --silent >/dev/null &&
  CATENA_API_KEY="$key" CATENA_ENDPOINT="${PUBLIC_API_URL:-http://localhost:8080}" node index.mjs)

echo "Events (newest first):"
call "$WEB/v1/environments/$env_id/events?limit=10" |
  node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{for(const e of JSON.parse(s).data)console.log(`  seq ${e.seq}  ${e.action.padEnd(16)} ${e.outcome.padEnd(8)} ${e.actor.id}`)})'
verify=$(call "$WEB/v1/environments/$env_id/chain/verify")
echo "Verify: $verify"
echo "$env_id" > .demo-env
# Fail loudly so CI can use this as the end-to-end test.
[[ "$verify" == *'"ok":true'* && "$verify" == *'"checked":4'* ]] || { echo "Expected ok:true with 4 events checked." >&2; exit 1; }
echo "Open $WEB/apps to see it in the dashboard."
