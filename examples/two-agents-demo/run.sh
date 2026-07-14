#!/usr/bin/env bash
# End-to-end demo: bring up Memgate + Postgres, create two agents, and run the
# allowed/allowed/allowed/denied scenario over MCP.
#
# Run from the repository root:  ./examples/two-agents-demo/run.sh
set -euo pipefail

cd "$(git rev-parse --show-toplevel 2>/dev/null || dirname "$(dirname "$(dirname "$(realpath "$0")")")")"

echo ">> Bringing up Postgres + Memgate (docker compose)..."
docker compose up --build -d

echo ">> Waiting for the MCP endpoint on :8088..."
for _ in $(seq 1 30); do
  code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 2 "http://localhost:8088/mcp" || true)"
  if [ -n "$code" ] && [ "$code" != "000" ]; then
    break
  fi
  sleep 1
done

# create_agent NAME ROLE -> prints the mg_live_ key
create_agent() {
  docker compose run --rm memgate agent create --name "$1" --role "$2" \
    | grep -oE 'mg_live_[0-9a-f]+'
}

echo ">> Creating agents..."
SUPPORT_KEY="$(create_agent support-bot support)"
FINANCE_KEY="$(create_agent finance-bot finance-bot)"
echo "   support-bot key: ${SUPPORT_KEY:0:16}..."
echo "   finance-bot key: ${FINANCE_KEY:0:16}..."

echo ">> Running scenario..."
MEMGATE_URL="http://localhost:8088/mcp" \
SUPPORT_KEY="$SUPPORT_KEY" \
FINANCE_KEY="$FINANCE_KEY" \
  go run ./examples/two-agents-demo

echo ""
echo ">> Audit trail (memgate audit):"
docker compose exec memgate memgate audit --limit 20
