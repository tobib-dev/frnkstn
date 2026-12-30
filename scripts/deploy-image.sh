#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo "Usage: $0 <dockerhub-user/repository> <project-id> <environment-id> <service-id> [api|tui]"
}

if [[ "${1:-}" == "--help" ]]; then
  usage
  exit 0
fi
if [[ $# -lt 4 || $# -gt 5 ]]; then
  usage >&2
  exit 1
fi

image_repo=$1
project=$2
environment=$3
service=$4
target=${5:-api}
if [[ ! "$image_repo" =~ ^[a-z0-9][a-z0-9._-]*/[a-z0-9][a-z0-9._-]*$ ]] ||
   [[ "$target" != "api" && "$target" != "tui" ]] ||
   [[ -z "$project" || -z "$environment" || -z "$service" ]]; then
  usage >&2
  exit 1
fi
for tool in docker railway jq; do
  command -v "$tool" >/dev/null || { echo "Missing required command: $tool" >&2; exit 1; }
done

repo_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
netrc_file=${NETRC_FILE:-$HOME/.netrc-frnkstn-build}
if [[ ! -r "$netrc_file" ]]; then
  echo "Private proto build credentials are not readable: $netrc_file" >&2
  exit 1
fi
image="$image_repo:latest"

source_config=$(railway api '
  query ImageSource($serviceId: String!, $environmentId: String!) {
    serviceInstance(serviceId: $serviceId, environmentId: $environmentId) {
      service { projectId }
      source { image repo }
    }
  }' --raw-var "serviceId=$service" --raw-var "environmentId=$environment" --compact)
if ! jq -e --arg project "$project" --arg image "$image" --arg repo "$image_repo" '
  .data.serviceInstance as $instance |
  ($instance.source.image // "" | sub("^docker.io/"; "")) as $source |
  $instance.service.projectId == $project and
  $instance.source.repo == null and ($source == $image or $source == $repo)
' <<< "$source_config" >/dev/null; then
  echo "Railway service must belong to project $project and use Docker image $image." >&2
  exit 1
fi

echo "Building $target as $image"
DOCKER_BUILDKIT=1 docker build --pull --platform linux/amd64 \
  --secret "id=netrc,src=$netrc_file" --target "$target" \
  --file "$repo_root/Dockerfile" --tag "$image" "$repo_root"
docker push "$image"
railway redeploy --project "$project" --environment "$environment" \
  --service "$service" --from-source --yes --json
echo "Deployment requested. Check its status with:"
echo "railway deployment list --project $project --environment $environment --service $service --json"
