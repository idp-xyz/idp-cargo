#!/usr/bin/env bash
# A place to try the API by hand (stage 3, the owner's decision of 2026-11-26): the tenant "trial" on the local
# PostgreSQL 16 instance "trial" (port 25438). The script 1. brings the instance up, migrates it and grants the
# application role; 2. writes a token key if there is none and mints a development token for each job role
# (cargo-api -mint-token -role: ops, warehouse, docs, finance, finance-manager, privacy, admin, consultant, compliance), each for a
# person of its own; 3. starts cargo-api -dev-tokens on 127.0.0.1:8097 against the instance (its evidence store a directory under $TRIAL_DIR, V2.161), after stopping the one this
# script started; 4. registers and verifies the forwarder's legal entity LE (the same commands on every run, so a second
# run changes nothing). Open http://127.0.0.1:8097/docs, press "Authorize" and paste a role's token: every route is
# there to read and try.
#
# The key, the tokens, the binaries and the server's pid and log are kept under $TRIAL_DIR (default
# /home/tops/idp-cargo-tools/trial), never in the repository; files with secrets have mode 600. The script prints the
# URLs and the paths, never the key or a token. Tokens live 24 hours: run "tokens" for new ones.
#
# "stage4" (V2.117) walks the owner's stage 4 scenarios (验收标准_阶段4_执行中的异常.md) through the running server, as the
# acceptance test does: each scenario, and each way of scenario 2, in a tenant of its own named stage4-<time>-<scenario>,
# the checks printed as they hold (and kept in $TRIAL_DIR/<run>.log); then a token for each job role of each of those
# tenants in $TRIAL_DIR/stage4/<tenant>/<role>.token, to open their workbenches and to-do lists on /docs.
# "stage5" (V2.132) does the same with the owner's stage 5 scenarios (验收标准_阶段5_打板与ULD.md), in
# $TRIAL_DIR/stage5/<tenant>/<role>.token.
# "stage6" (V2.143) does the same with the walks of stage 6 (验收标准_阶段6_跟踪与里程碑.md): the milestones of an air
# consolidation and of an ocean LCL consolidation, in $TRIAL_DIR/stage6/<tenant>/<role>.token. Since V2.147 they end
# with the three lines walked to the delivery (an air consolidation offloaded and re-planned, an LCL box rolled to the
# next voyage, an air transit), which a second run replays in new tenants.
# "stage7" (V2.148) does the same with the walks of stage 7, customs (验收标准_阶段7_报关与舱单.md), in
# $TRIAL_DIR/stage7/<tenant>/<role>.token.
#
# Since V2.147 the script also starts cargo-worker next to the server (its pid and log under $TRIAL_DIR): it refreshes
# the exception cases of the tenant "trial" on its events and every five minutes, so that what is tried by hand opens
# and resolves its cases as it would in production. The walks refresh their own cases at the hours they walk, so the
# worker leaves their tenants alone (-tenants trial); "stop" stops both.
#
# "stage8" (V2.166) does the same with the walks of stage 8 (验收标准_阶段8_费用余下与后台作业.md 十四), whose tenants the
# trial's worker serves (stage8-*): their steps wait for its subscriptions and its schedule.
# "stage9" (V2.171) walks stage 9 (验收标准_阶段9_试点前.md 六 4): a carrier's events through the inbound connection to the
# timeline (the worker serves stage9-* too), and who may read what.
# "stage10" (V2.174) walks stage 10 (验收标准_阶段10_收尾余项.md 四 3): a person's request from its opening to the copy and
# the close, a carrier's booking replies through the inbound connection, dangerous goods on a ULD, and the worker's
# automatic credit hold (the worker serves stage10-* too).
# Usage: tools/demo/trial.sh [up|tokens|stop|stage4|stage5|stage6|stage7|stage8|stage9|stage10]
set -euo pipefail

dir=${TRIAL_DIR:-/home/tops/idp-cargo-tools/trial}
addr=127.0.0.1:8097
tenant=trial
roles="ops warehouse docs finance finance-manager privacy admin consultant compliance"
root=$(cd "$(dirname "$0")/../.." && pwd)
cd "$root"
mkdir -p "$dir/bin" "$dir/tokens"
chmod 700 "$dir"
umask 077

stop_one() {
  # only the process this script started, by its pid, and only while it is still the program it started
  if [ -f "$dir/$1.pid" ]; then
    pid=$(cat "$dir/$1.pid")
    exe=$(readlink "/proc/$pid/exe" 2>/dev/null || true)
    if [ "${exe% (deleted)}" = "$dir/bin/$2" ]; then
      kill "$pid"
      for _ in $(seq 1 50); do kill -0 "$pid" 2>/dev/null || break; sleep 0.2; done
    fi
    rm -f "$dir/$1.pid"
  fi
}

stop_server() {
  stop_one worker cargo-worker
  stop_one api cargo-api
}

mint_tokens() {
  if [ ! -s "$dir/token.key" ]; then
    head -c 32 /dev/urandom | base64 -w0 > "$dir/token.key"
  fi
  chmod 600 "$dir/token.key"
  export IDP_CARGO_API_TOKEN_KEY=$(cat "$dir/token.key")
  for role in $roles; do
    "$dir/bin/cargo-api" -mint-token -tenant $tenant -actor "$role-1" -role "$role" -ttl 24h > "$dir/tokens/$role.token"
  done
  chmod 600 "$dir"/tokens/*.token
}

action=${1:-up}
case "$action" in
  stop) stop_server; echo "trial: stopped"; exit 0 ;;
esac

go build -o "$dir/bin/cargo-api" ./cmd/cargo-api
go build -o "$dir/bin/cargo-migrate" ./cmd/cargo-migrate
go build -o "$dir/bin/cargo-worker" ./cmd/cargo-worker

if [ "$action" = tokens ]; then mint_tokens; echo "trial: tokens in $dir/tokens/<role>.token"; exit 0; fi

if [ "$action" = stage4 ] || [ "$action" = stage5 ] || [ "$action" = stage6 ] || [ "$action" = stage7 ] || [ "$action" = stage8 ] || [ "$action" = stage9 ] || [ "$action" = stage10 ]; then
  curl -fsS "http://$addr/readyz" >/dev/null 2>&1 || { echo "trial: no server on $addr; run tools/demo/trial.sh first" >&2; exit 1; }
  export IDP_CARGO_API_TOKEN_KEY=$(cat "$dir/token.key")
  run=$action-$(date -u +%m%d%H%M)
  status=0
  "$dir/bin/cargo-api" -walk-$action "http://$addr" -tenant "$run" > "$dir/$run.log" 2>&1 < /dev/null || status=$?
  cat "$dir/$run.log"
  for t in $(grep -o "(tenant $run-[^)]*)" "$dir/$run.log" | sed 's/(tenant \(.*\))/\1/'); do
    mkdir -p "$dir/$action/$t"
    for role in ops warehouse docs finance finance-manager compliance; do # the compliance staff: screening (V2.157)
      "$dir/bin/cargo-api" -mint-token -tenant "$t" -actor "$role-1" -role "$role" -ttl 24h > "$dir/$action/$t/$role.token"
    done
  done
  chmod -R go-rwx "$dir/$action"
  echo "trial: the scenarios' tenants $run-<scenario>; a token for each role in $dir/$action/<tenant>/<role>.token; the walk's log $dir/$run.log"
  exit $status
fi

tools/localpg/localpg.sh up trial
eval "$(tools/localpg/localpg.sh env trial)"
"$dir/bin/cargo-migrate" -manifest migrations/manifest/contexts.txt -apply | tail -n 1
tools/localpg/localpg.sh grants trial

mint_tokens
stop_server
mkdir -p "$dir/evidence" && chmod 700 "$dir/evidence"
# the web UI (V2.178): built from web/ by its lockfile (V2.179) when pnpm is at hand, else the last build, else a
# placeholder page
if [ -f web/package.json ] && command -v pnpm >/dev/null 2>&1; then
  (cd web && pnpm install --frozen-lockfile --silent && pnpm build) > "$dir/web-build.log" 2>&1 < /dev/null ||
    { echo "trial: the web UI did not build; see $dir/web-build.log" >&2; exit 1; }
fi
ui="$(pwd)/web/dist"
[ -f "$ui/index.html" ] || ui="$(pwd)/tools/demo/ui-placeholder"
# no rate limits in the trial (V2.168): its walks send requests one after another, faster than a person
IDP_CARGO_API_TOKEN_KEY=$(cat "$dir/token.key") IDP_CARGO_EVIDENCE_DIR="$dir/evidence" IDP_CARGO_RATE_PER_ACTOR=0 IDP_CARGO_RATE_PER_TENANT=0 \
  nohup "$dir/bin/cargo-api" -dev-tokens -ui-dir "$ui" -addr $addr > "$dir/api.log" 2>&1 < /dev/null &
echo $! > "$dir/api.pid"
for _ in $(seq 1 50); do
  curl -fsS "http://$addr/readyz" >/dev/null 2>&1 && break
  kill -0 "$(cat "$dir/api.pid")" 2>/dev/null || { echo "trial: cargo-api stopped; see $dir/api.log" >&2; exit 1; }
  sleep 0.2
done
# the trial's tenant and, since V2.166, the stage 8 walks' tenants, whose steps wait for the worker's subscriptions and its
# schedule (checked every 30 seconds here); the other walks refresh their own cases. The stubs of the ERP and the
# e-invoice provider (V2.165; 验收标准_阶段8 十三之二 3), the trial's only
nohup "$dir/bin/cargo-worker" -tenants "$tenant,stage8-*,stage9-*,stage10-*" -check-every 30s -credit-check-every 30s -erp stub -einvoice stub > "$dir/worker.log" 2>&1 < /dev/null &
echo $! > "$dir/worker.pid"
sleep 1
kill -0 "$(cat "$dir/worker.pid")" 2>/dev/null || { echo "trial: cargo-worker stopped; see $dir/worker.log" >&2; exit 1; }

# the forwarder's legal entity, the same commands on every run (a second run replays them)
[ -s "$dir/seed-at" ] || date -u -d '1 hour ago' +%Y-%m-%dT%H:00:00Z > "$dir/seed-at"
at=$(cat "$dir/seed-at")
admin=$(cat "$dir/tokens/admin.token")
call() {
  curl -fsS -o /dev/null -X POST "http://$addr$1" -H "Authorization: Bearer $admin" -H "Content-Type: application/json" \
    -H "Idempotency-Key: $2" ${3:+-H "If-Match: $3"} --data "$4" < /dev/null
}
call /v1/legal-entities trial-le-1 "" '{"legal_entity_id":"LE","registered_name":"Trial Forwarding Co., Ltd.","jurisdiction":"CN","evidence_ref":"business licence","occurred_at":"'"$at"'"}'
call /v1/legal-entities/LE/verify trial-le-2 '"1"' '{"occurred_at":"'"$at"'"}' || true

# stage 8's demonstration (V2.166; 验收标准_阶段8 十四 3): LE's finance policy, its first accounting month (the seed's, in
# UTC+8) and its posting keys, by the finance manager; replayed on a second run as the commands above
fm=$(cat "$dir/tokens/finance-manager.token")
fcall() {
  curl -fsS -o /dev/null -X POST "http://$addr$1" -H "Authorization: Bearer $fm" -H "Content-Type: application/json" \
    -H "Idempotency-Key: $2" --data "$3" < /dev/null
}
month=$(TZ=Asia/Shanghai date -d "$at" +%Y-%m)
fcall /v1/fin/legal-entities/LE/policy trial-fin-1 '{"functional_currency":"CNY","book_code":"MAIN","occurred_at":"'"$at"'"}' || true
fcall /v1/fin/legal-entities/LE/accounting-periods trial-fin-2 '{"period":"'"$month"'","occurred_at":"'"$at"'"}' || true
n=3
for k in "@RECEIVABLE 1122" "@PAYABLE 2202" "@DEFERRED_REVENUE 2203" "@DEFERRED_COST 1405" "@SUSPENSE 1901" "REVENUE:AIR_FREIGHT 6001.01" \
  "COST:AIR_FREIGHT 6401.01" "REVENUE:OCEAN_FREIGHT 6001.02" "COST:OCEAN_FREIGHT 6401.02"; do
  fcall /v1/fin/legal-entities/LE/posting-keys trial-fin-$n '{"subject":"'"${k% *}"'","posting_key":"'"${k#* }"'","occurred_at":"'"$at"'"}' || true
  n=$((n + 1))
done

echo "trial: the API's page http://$addr/docs (tenant $tenant, development tokens), its document http://$addr/docs/openapi.json"
echo "trial: a token for each role in $dir/tokens/<role>.token ($roles); server pid $(cat "$dir/api.pid"), log $dir/api.log"
echo "trial: cargo-worker refreshes the exception cases of the tenant $tenant; pid $(cat "$dir/worker.pid"), log $dir/worker.log"
