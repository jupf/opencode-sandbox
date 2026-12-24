# Tool images used outside the image builds. They are listed here so that
# they are kept up to date like the base images (Dependabot for the images of
# Docker Hub, scripts/update-pins.sh for the others); this file is never
# built. One line per image: FROM <image>:<tag>@sha256:<digest> AS <name>
#
#   go        build container for ocbox: Makefile (GO_IMAGE), install.cmd
#   gitleaks  secret scan: .github/workflows/ci.yml, scripts/git-hooks/pre-commit
#   ruff      Python linter: Makefile (RUFF_IMAGE), rules in ruff.toml
#   docker    only for ci/gitlab-ci.example.yml (scripts/update-pins.sh copies it)
#
# Look up an image: awk '$1=="FROM" && $4=="<name>" {print $2}' tools/Dockerfile
FROM golang:1.27@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS go
FROM ghcr.io/gitleaks/gitleaks:v8.30.1@sha256:c00b6bd0aeb3071cbcb79009cb16a60dd9e0a7c60e2be9ab65d25e6bc8abbb7f AS gitleaks
FROM ghcr.io/astral-sh/ruff:0.17.8@sha256:49a800f3cfca89f992186078528dc5b8d331c25256b215b598dabcaa982f98fb AS ruff
FROM docker:29@sha256:2e5afaf0dca61bfd7da2939d4d446772b9fdcd2f9da0d18a4613d4a454dfb30c AS docker
