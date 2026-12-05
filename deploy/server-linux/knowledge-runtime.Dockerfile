# 运行时与代码分离；发布代码及同版本 engine 由只读挂载提供。
FROM python:3.12-slim-bookworm
COPY knowledge/requirements.txt /tmp/requirements.txt
RUN python -m pip install --no-cache-dir -r /tmp/requirements.txt \
    && python -m pip freeze --all > /opt/knowledge-requirements.lock \
    && rm /tmp/requirements.txt
RUN groupadd --gid 10001 easyshare && useradd --uid 10001 --gid 10001 --no-create-home --shell /usr/sbin/nologin easyshare
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
USER 10001:10001
CMD ["python", "--version"]
