# Image du connecteur Claude DNS (kube/mcp-dns) : binaire Go statique → distroless.
#   docker build -t talos-mcp-dns kube/mcp-dns/app
# Buildée et poussée sur ghcr par .github/workflows/mcp-dns-image.yml.

FROM golang:1.27.3-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go vet ./... && go test ./... && go build -trimpath -ldflags="-s -w" -o /mcp-dns .

# Runtime : pas de shell ni de paquets, utilisateur nonroot (65532). Certificats CA inclus (API OVH en HTTPS).
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /mcp-dns /mcp-dns
USER 65532:65532
EXPOSE 8000
ENTRYPOINT ["/mcp-dns"]
