FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} \
    GOWORK=off go build -trimpath -buildvcs=false -o /out/connectivityd ./cmd/connectivityd

FROM gcr.io/distroless/static-debian13:nonroot
WORKDIR /app
COPY --from=build /out/connectivityd /app/connectivityd
USER 65532:65532
ENTRYPOINT ["/app/connectivityd"]
