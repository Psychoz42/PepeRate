#!/usr/bin/env bash
set -euo pipefail

origin=${1:?Set the site origin}
prefix=${2:-}
curl_options=(--silent --show-error --max-time 10)
if [[ -n ${3:-} ]]; then
    curl_options+=(--noproxy '*' --resolve "$3")
fi

page="$origin$prefix/"
html=$(curl "${curl_options[@]}" --fail --retry 8 --retry-connrefused --retry-delay 2 "$page")
grep -q '<title>PepeRate</title>' <<< "$html"
assets=$(grep -oE '(src|href)="(\./|/)?assets/[^"]+"' <<< "$html")
while IFS= read -r asset; do
    asset=${asset#*\"}
    asset=${asset%\"}
    asset=${asset#./}
    curl "${curl_options[@]}" --fail "${page}${asset#/}" > /dev/null
done <<< "$assets"

curl "${curl_options[@]}" --fail "${page}api/v1/health" |
    jq -e '.status == "ok"' > /dev/null
curl "${curl_options[@]}" --fail "${page}api/v1/worlds" |
    jq -e '([.worlds[].id] | sort) == ["mf", "mp1", "mp2", "tz"]' > /dev/null

if [[ -n $prefix ]]; then
    for path in / /api/v1/health; do
        [[ $(curl "${curl_options[@]}" --output /dev/null --write-out '%{http_code}' "$origin$path") == 404 ]]
    done
    [[ $(curl "${curl_options[@]}" --fail --output /dev/null --write-out '%{redirect_url}' "$origin$prefix") == "$page" ]]
fi

echo 'Smoke checks passed'
