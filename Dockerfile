FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
# The loader and the module must come from the same Go version.
RUN cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" static/wasm_exec.js \
 && GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w" -o static/kasenc.wasm ./pkg/encryption \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.Version=${VERSION}" -o /emsgkas .

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /emsgkas ./
COPY --from=build /src/static ./static
COPY --from=build /src/templates ./templates
ENV PORT=4000
EXPOSE 4000
USER 65532:65532
ENTRYPOINT ["/app/emsgkas"]
