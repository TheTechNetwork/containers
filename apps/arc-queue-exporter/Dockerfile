# syntax=docker/dockerfile:1
# Lists GitHub Actions jobs waiting for our runner scale sets as Prometheus
# metrics. Standard library only; see main.go.

FROM docker.io/library/golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod main.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /arc-queue-exporter .

FROM gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /arc-queue-exporter /arc-queue-exporter
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/arc-queue-exporter"]
