FROM busybox:1.37@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
RUN echo @NONCE@
ARG CB_SENTINEL
RUN echo "$CB_SENTINEL"
RUN --mount=type=bind,source=app,target=/src cat /src/a.txt
