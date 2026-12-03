FROM python:3.13-slim
WORKDIR /app
COPY scraper/pyproject.toml ./
COPY scraper/shopping_scraper ./shopping_scraper
RUN pip install --no-cache-dir .
ENTRYPOINT ["python", "-m", "shopping_scraper"]
CMD ["prices"]
