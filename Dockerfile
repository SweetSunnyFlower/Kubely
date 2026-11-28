# kubely-server: API + web UI in one image.
FROM node:22-alpine AS web
WORKDIR /web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags=-s -o /kubely-server ./cmd/server

FROM gcr.io/distroless/static:nonroot
COPY --from=build /kubely-server /kubely-server
COPY --from=web /web/dist /web
ENV KUBELY_WEB_DIR=/web KUBELY_HTTP_ADDR=:8080
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/kubely-server"]
