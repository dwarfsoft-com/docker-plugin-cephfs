FROM golang:1.27-alpine AS build

RUN apk add --no-cache --virtual .deps build-base ceph-dev
RUN apk add --no-cache gcc musl-dev

WORKDIR /go/src/app
COPY . .

RUN go install -a --ldflags '-extldflags "-static"' ./cmd/docker-plugin-cephfs

CMD ["/go/bin/docker-plugin-cephfs"]

FROM alpine
RUN apk add --no-cache ceph-common
COPY --from=build /go/bin/docker-plugin-cephfs /usr/local/bin/
CMD ["docker-plugin-cephfs"]