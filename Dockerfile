FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/teampulse ./cmd/teampulse && mkdir /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/teampulse /teampulse
COPY --from=build --chown=nonroot:nonroot /out/data /data
ENV TEAMPULSE_DATABASE_PATH=/data/teampulse.db
VOLUME /data
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/teampulse"]
