# Tool images used outside the image builds. They are listed here so that
# Dependabot (docker) keeps them up to date like the base images; this file
# is never built. One line per image: FROM <image>:<tag>@sha256:<digest> AS <name>
#
#   go        build container for ocbox: Makefile (GO_IMAGE), install.cmd
#   gitleaks  secret scan: .github/workflows/ci.yml, scripts/git-hooks/pre-commit
#   docker    only for ci/gitlab-ci.example.yml (scripts/update-pins.sh copies it)
#
# Look up an image: awk '$1=="FROM" && $4=="<name>" {print $2}' tools/Dockerfile
FROM golang:1.27@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS go
FROM ghcr.io/gitleaks/gitleaks:v8.30.1@sha256:c00b6bd0aeb3071cbcb79009cb16a60dd9e0a7c60e2be9ab65d25e6bc8abbb7f AS gitleaks
FROM docker:29@sha256:2e5afaf0dca61bfd7da2939d4d446772b9fdcd2f9da0d18a4613d4a454dfb30c AS docker
