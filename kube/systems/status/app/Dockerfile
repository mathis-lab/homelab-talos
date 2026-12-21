# Image du dashboard status : front Vite → embarqué dans le binaire Go → distroless.
#   docker build -t talos-status kube/systems/status/app
# Buildée et poussée sur ghcr (sha-<commit>) par .github/workflows/systems-deploy.yml.

# 1) Front (Preact + uPlot) → web/dist
FROM node:24.22.1-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# 2) Binaire Go statique, avec web/dist embarqué (go:embed)
FROM golang:1.27.3-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN go vet ./... && go test ./... && go build -trimpath -ldflags="-s -w" -o /status .

# 3) Runtime : pas de shell ni de paquets, utilisateur nonroot (65532)
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /status /status
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/status"]
