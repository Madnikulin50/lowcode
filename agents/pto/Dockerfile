# deploy-stage — binary is built by `make build-linux` (same as the main project)
FROM ubuntu:24.04 AS deploy-stage

# pdfcpu (pure Go, в бинаре) + внешние бинарники подготовки документов,
# как в python-образе: tesseract OCR, libreoffice (docx->pdf), poppler
# (pdftoppm — растр страниц для читателя), unar/rar для архивов.
RUN apt-get -y update \
 && apt-get -y install --no-install-recommends \
    ca-certificates \
    curl \
    tesseract-ocr \
    tesseract-ocr-rus \
    tesseract-ocr-eng \
    poppler-utils \
    libreoffice-writer \
    fonts-liberation \
    fonts-dejavu-core \
    libarchive-tools \
    unar \
 && rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY bin/pto-agent ./pto-agent
# Методология и контракты — неизменяемые артефакты обработчика.
COPY assets/config ./config
COPY assets/methodology ./methodology
COPY assets/calculation_templates ./calculation_templates

EXPOSE 8101

HEALTHCHECK --interval=30s --start-period=15s --timeout=10s --retries=3 \
    CMD curl --silent --fail --fail-early http://127.0.0.1:8101/health || exit 1

ENTRYPOINT ["./pto-agent"]
CMD ["--listen", ":8101"]
