# Build a static binary, then ship it on a minimal base image.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /rydr ./cmd/rydr

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /rydr /rydr
ENV RYDR_DATA=/data RYDR_LISTEN=:8080
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/rydr"]
CMD ["serve"]
