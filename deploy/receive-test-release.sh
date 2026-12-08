#!/usr/bin/env bash
set -euo pipefail
umask 077

root=/opt/peperate-test
revisions="$root/releases"
revision=${SSH_ORIGINAL_COMMAND:-}
[[ $revision =~ ^[0-9a-f]{40}$ ]] || { echo 'Expected a Git commit SHA' >&2; exit 2; }

exec 9>"$root/deploy.lock"
flock -w 300 9

compose() {
    local directory=$1
    shift
    local sha=${directory##*/}
    sha=${sha%%.*}
    PEPERATE_API_IMAGE="peperate-api:$sha" PEPERATE_CADDY_IMAGE="peperate-caddy:$sha" \
        docker compose --project-name peperate-test --env-file "$root/.env" \
        -f "$directory/compose.yaml" -f "$directory/compose.test-deploy.yaml" "$@"
}

start_release() {
    compose "$1" up -d --wait --wait-timeout 120 --no-build --pull never --remove-orphans
}

current=$(readlink -f "$root/current" || true)
if [[ -f $current/compose.yaml && ${current##*/} == "$revision."* ]]; then
    cat > /dev/null
    echo "Revision $revision is already deployed"
    exit 0
fi

release=$(mktemp -d "$revisions/$revision.XXXXXXXX")
cleanup() {
    if [[ $(readlink -f "$root/current" || true) != "$release" ]]; then
        rm -rf -- "$release"
    fi
}
trap cleanup EXIT

tar -x -C "$release" --no-same-owner --no-same-permissions -- \
    ./compose.yaml ./compose.test-deploy.yaml ./smoke-test.sh ./images.tar.gz
docker image load -i "$release/images.tar.gz"
rm -- "$release/images.tar.gz"
if ! docker image inspect postgres:17-alpine > /dev/null 2>&1; then
    docker pull postgres:17-alpine
fi

site=$(compose "$release" config --format json |
    jq -ce '.services.caddy.environment | [.PEPERATE_SITE_ADDRESS, .PEPERATE_SITE_PREFIX]')
origin=$(jq -er '"https://" + .[0] | select(test("^https://[a-zA-Z0-9.-]+$"))' <<< "$site")
prefix=$(jq -er '.[1] | select(test("^/[a-zA-Z0-9_-]+$"))' <<< "$site")
resolver="${origin#https://}:443:127.0.0.1"

check_site() {
    local attempt
    for ((attempt = 0; attempt < 24; attempt++)); do
        if curl --noproxy '*' --resolve "$resolver" --fail --silent --max-time 5 "$origin$prefix/api/v1/health" > /dev/null; then
            bash "$release/smoke-test.sh" "$origin" "$prefix" "$resolver"
            return
        fi
        sleep 5
    done
    echo 'The site did not become available over HTTPS' >&2
    return 1
}

if ! start_release "$release" || ! check_site; then
    echo 'Deployment checks failed' >&2
    if [[ -f $current/compose.yaml ]]; then
        echo 'Restoring the previous application images' >&2
        start_release "$current"
    fi
    exit 1
fi

ln -sTfn "$release" "$root/current.next"
mv -Tf -- "$root/current.next" "$root/current"
for old in "$revisions"/*; do
    if [[ $old == "$release" || $old == "$current" || ! -d $old ]]; then
        continue
    fi
    old_sha=${old##*/}
    old_sha=${old_sha%%.*}
    [[ $old_sha =~ ^[0-9a-f]{40}$ ]] || continue
    rm -rf -- "$old"
    if [[ $old_sha != "$revision" && ${current##*/} != "$old_sha."* ]]; then
        docker image rm "peperate-api:$old_sha" "peperate-caddy:$old_sha" > /dev/null 2>&1 || true
    fi
done
echo "Deployed revision $revision"
