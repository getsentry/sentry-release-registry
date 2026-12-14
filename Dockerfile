FROM us-docker.pkg.dev/sentryio/dhi-mirror/python:3.14-debian13-dev AS builder

ENV PIP_NO_CACHE_DIR=off
ENV PIP_DISABLE_PIP_VERSION_CHECK=on

RUN python3 -m venv --without-pip /.venv

COPY api-server/requirements-base.txt /tmp/
RUN pip --python /.venv/bin/python3 install -r /tmp/requirements-base.txt

FROM us-docker.pkg.dev/sentryio/dhi-mirror/python:3.14-debian13

COPY --from=builder /.venv /.venv

WORKDIR /work
COPY . .

ENV \
  PATH=/.venv/bin:$PATH \
  PYTHONPATH=/work/api-server \
  FLASK_APP=apiserver \
  FLASK_ENV=production

# Smoke test
RUN ["flask", "routes"]

EXPOSE 5030

ENTRYPOINT ["granian"]

CMD ["--interface", "wsgi", "--host", "0.0.0.0", "apiserver:app"]
