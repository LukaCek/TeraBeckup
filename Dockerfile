FROM golang:1.25-bookworm AS build
ARG TERABOX_REF=38482fe6bdabae350c627a43d3a4f57691bfb725
RUN git clone https://github.com/mill-master/rclone-terabox.git /src \
 && git -C /src checkout --detach "$TERABOX_REF" \
 && git -C /src rev-parse HEAD > /src/upstream-commit.txt \
 && cd /src && RCLONE_VERSION=v1.75.0 bash build.sh

FROM golang:1.25-bookworm AS engine-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN mkdir -p /out && CGO_ENABLED=1 go build -mod=readonly -trimpath -o /out/terabeckup ./cmd/terabeckup

FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates restic python3 python3-opencv qrencode diffutils \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --uid 10001 --create-home tester \
 && mkdir /work && chown tester:tester /work && chmod 700 /work
COPY --from=build /src/bin/rclone /usr/local/bin/rclone
COPY --from=build /src/bin/terabox-login /usr/local/bin/terabox-login
COPY --chmod=755 scripts/terabox-web-login.py /usr/local/bin/terabox-web-login
COPY --chmod=755 scripts/terabeckup-appliance.sh /usr/local/bin/terabeckup-appliance
COPY --from=build /src/upstream-commit.txt /usr/local/share/terabox-upstream-commit.txt
COPY --chmod=755 test.sh /usr/local/bin/terabackup-test
COPY --chmod=755 local-test.sh /usr/local/bin/terabackup-local-test
COPY --from=engine-build /out/terabeckup /usr/local/bin/terabeckup
COPY --chmod=755 engine-demo-init.py /usr/local/bin/engine-demo-init
COPY --chmod=755 engine-demo-test.py /usr/local/bin/engine-demo-test
USER tester
ENV RCLONE_CONFIG=/work/rclone.conf
ENV HOME=/home/tester
WORKDIR /work
CMD ["bash"]
