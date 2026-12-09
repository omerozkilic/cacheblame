# syntax=docker/dockerfile:1.10
ARG BASE=busybox:1.37
FROM ${BASE}
ARG CB_ARG=synthetic-default
ENV DIR=/w
WORKDIR $DIR
COPY a.txt ./
RUN echo one && \
    cat a.txt > /tmp/x
RUN echo one && \
    cat a.txt > /tmp/x
COPY a.txt ./
RUN <<EOT
echo heredoc $CB_ARG > /tmp/h
EOT

FROM busybox:1.37
COPY --from=0 /w/a.txt /a.txt
COPY b.txt /
RUN cat /a.txt /b.txt
