# --- frontend ---
FROM node:24-trixie-slim AS frontend
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund --ignore-scripts
COPY . .
RUN node scripts/copy-worklet.mjs && npm run build

# --- backend ---
FROM golang:1.27-trixie AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
COPY internal ./internal
COPY --from=frontend /app/internal/webui/dist ./internal/webui/dist
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" -o /out/kanta .

# --- runtime: the binary only, no shell ---
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=backend /out/kanta /app/kanta
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/app/kanta"]
CMD ["serve"]
