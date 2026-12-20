FROM node:26.0.0-bookworm-slim
WORKDIR /app
COPY smart-contract/iota/package.json smart-contract/iota/package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts
COPY smart-contract/iota/attestation-service.ts ./
USER node
# Listen on the Compose network only; the service is not published on the host.
ENV IOTA_SERVICE_HOST=0.0.0.0 IOTA_SERVICE_PORT=8091
EXPOSE 8091
CMD ["node", "attestation-service.ts"]
