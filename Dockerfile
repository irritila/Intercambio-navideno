FROM golang:1.24 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /intercambio .

FROM gcr.io/distroless/static-debian12
COPY --from=build /intercambio /intercambio
ENV DB_PATH=/data/intercambio.db ADDR=:8080
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/intercambio"]
