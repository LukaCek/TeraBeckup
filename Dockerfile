FROM golang:1.25-bookworm AS build
ARG TERABOX_REF=38482fe6bdabae350c627a43d3a4f57691bfb725
RUN git clone https://github.com/mill-master/rclone-terabox.git /src \
 && git -C /src checkout --detach "$TERABOX_REF" \
 && git -C /src rev-parse HEAD > /src/upstream-commit.txt \
 && cd /src && RCLONE_VERSION=v1.75.0 bash build.sh

FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates restic python3 python3-opencv qrencode diffutils \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --uid 10001 --create-home tester \
 && mkdir /work && chown tester:tester /work && chmod 700 /work
COPY --from=build /src/bin/rclone /usr/local/bin/rclone
COPY --from=build /src/bin/terabox-login /usr/local/bin/terabox-login
COPY --from=build /src/upstream-commit.txt /usr/local/share/terabox-upstream-commit.txt
COPY --chmod=755 test.sh /usr/local/bin/terabackup-test
COPY --chmod=755 local-test.sh /usr/local/bin/terabackup-local-test
USER tester
ENV RCLONE_CONFIG=/work/rclone.conf
ENV HOME=/home/tester
WORKDIR /work
CMD ["bash"]
