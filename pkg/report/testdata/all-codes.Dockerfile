# syntax=docker/dockerfile-upstream:master
FROM node:24-slim AS web
WORKDIR /app
COPY . .
RUN npm ci
RUN npm run build

FROM golang:1.27 AS build
ARG GIT_COMMIT
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -ldflags "-X main.commit=$GIT_COMMIT" -o /out/app .
