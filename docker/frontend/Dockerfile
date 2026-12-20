FROM node:26.0.0-bookworm-slim AS build
WORKDIR /app
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend ./
ARG VITE_PRIVATE_BADGE_CONTRACT_ADDRESS
ARG VITE_SEPOLIA_BADGE_CONTRACT_ADDRESS
ARG VITE_PRIVATE_RPC_URL
ARG VITE_SEPOLIA_REGISTRY
ARG VITE_SEPOLIA_RPC_URL
RUN npm run build

FROM nginx:1.28.0-alpine
COPY docker/frontend/default.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
