#!/usr/bin/env bash
set -euo pipefail
fail() { echo "$1" >&2; exit 1; }
registry=harbor.local.moglas.cn
repository="$registry/library/sub-2-rl"
[[ $REVISION =~ ^[0-9a-f]{40}$ && $IMAGE_TAG =~ ^[0-9a-f]{9}-[0-9]{14}$ ]] || fail "Invalid revision or tag"
[[ ${IMAGE_TAG:0:9} == "${REVISION:0:9}" ]] || fail "Tag does not match revision"
image="$repository:$IMAGE_TAG"
if [[ $1 == cleanup ]]; then
    docker image rm "$image" >/dev/null 2>&1 || true
    exit 0
fi
[[ $(git rev-parse HEAD) == "$REVISION" && $(git rev-parse refs/remotes/origin/main) == "$REVISION" ]] || fail "Checkout does not match origin/main"
version=$(git show "$REVISION:backend/cmd/server/VERSION" | tr -d '[:space:]')
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+([+-][A-Za-z0-9.-]+)?$ ]] || fail "Invalid version"
temp=$(mktemp -d)
trap 'rm -rf -- "$temp"' EXIT

case "${1:-}" in
build)
    git archive "$REVISION" | tar -x -C "$temp"
    # Use the agent's built-in Dockerfile frontend without fetching docker/dockerfile.
    sed -i.bak '1{/^# syntax=docker\/dockerfile:1\.7$/d;}' "$temp/Dockerfile"
    rm "$temp/Dockerfile.bak"
    # Reuse the build node's egress for dependency downloads only.
    HTTPS_PROXY=$(docker info --format '{{.HTTPSProxy}}')
    export HTTPS_PROXY
    docker buildx build --platform linux/amd64 --load --provenance=false \
        --build-arg HTTPS_PROXY --build-arg 'GOPROXY=https://proxy.golang.org|https://goproxy.cn|direct' \
        --build-arg GOSUMDB=sum.golang.org --build-arg "VERSION=$version" \
        --build-arg "COMMIT=$REVISION" --build-arg "DATE=$(date -u +%FT%TZ)" \
        --label "org.opencontainers.image.revision=$REVISION" \
        --label "org.opencontainers.image.version=$version" \
        --label org.opencontainers.image.source=https://github.com/kiiik0120/sub2api \
        --tag "$image" "$temp"
    docker run --rm --network none --platform linux/amd64 "$image" -version 2>&1 |
        grep -F "Sub2API $version (commit: $REVISION,"
    ;;
publish)
    [[ $(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image") == "$REVISION" ]] || fail "Image revision mismatch"
    export DOCKER_CONFIG="$temp"
    printf '%s' "$HARBOR_PASSWORD" | docker login "$registry" --username "$HARBOR_USER" --password-stdin
    unset HARBOR_PASSWORD HARBOR_USER
    docker push "$image" | tee "$temp/push.log"
    digest=$(awk '/digest: sha256:/ {print $3}' "$temp/push.log")
    [[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || fail "Missing push digest"
    remote=$(docker buildx imagetools inspect "$image" --format '{{json .Manifest}}' |
        python3 -c 'import json,sys; print(json.load(sys.stdin)["digest"])')
    [[ $remote == "$digest" ]] || fail "Remote digest mismatch"
    printf '%s\n%s@%s\ncommit=%s\nversion=%s\nplatform=linux/amd64\n' \
        "$image" "$repository" "$digest" "$REVISION" "$version" | tee image.txt
    ;;
*) exit 2 ;;
esac
