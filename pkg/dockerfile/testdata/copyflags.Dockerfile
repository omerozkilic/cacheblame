FROM alpine
COPY --from=build --exclude=.git/ --parents --chown=app --link a b /dst/
