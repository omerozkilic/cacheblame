FROM busybox:1.37 AS ok
RUN sleep 1 && echo fine > /ok

FROM busybox:1.37 AS bad
COPY a.txt /
RUN echo failing && exit 3

FROM ok
COPY --from=bad /a.txt /
