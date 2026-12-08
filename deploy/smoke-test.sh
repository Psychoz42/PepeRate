#!/usr/bin/env bash
set -euo pipefail

origin=${1:?Set the site origin}
prefix=${2:-}
page="$origin$prefix/"
html=$(curl --fail --silent --show-error --retry 8 --retry-connrefused --retry-delay 2 --max-time 10 "$page")
grep -q '<title>PepeRate</title>' <<< "$html"
assets=$(grep -oE '(src|href)="(\./|/)?assets/[^"]+"' <<< "$html")
while IFS= read -r asset; do
    asset=${asset#*\"}
    asset=${asset%\"}
    asset=${asset#./}
    curl --fail --silent --show-error --max-time 10 "${page}${asset#/}" > /dev/null
done <<< "$assets"

curl --fail --silent --show-error --max-time 10 "${page}api/v1/health" |
    jq -e '.status == "ok"' > /dev/null
curl --fail --silent --show-error --max-time 10 "${page}api/v1/worlds" |
    jq -e '([.worlds[].id] | sort) == ["mf", "mp1", "mp2", "tz"]' > /dev/null

if [[ -n $prefix ]]; then
    for path in / /api/v1/health; do
        [[ $(curl --silent --show-error --max-time 10 --output /dev/null --write-out '%{http_code}' "$origin$path") == 404 ]]
    done
    [[ $(curl --fail --silent --show-error --max-time 10 --output /dev/null --write-out '%{redirect_url}' "$origin$prefix") == "$page" ]]
fi

echo 'Smoke checks passed'
