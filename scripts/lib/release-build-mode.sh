#!/usr/bin/env bash

# A manual release refresh and a version tag both use the stable panel version.
is_development_build() {
  [[ ${GITHUB_REF:-} != refs/tags/* && -z ${REFRESH_RELEASE_TAG:-} ]]
}
