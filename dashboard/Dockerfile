FROM node:22-bookworm-slim AS builder
WORKDIR /src
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
RUN npm run build

FROM nginx:1.27-alpine
COPY --from=builder /src/dist /usr/share/nginx/html
COPY nginx.conf /etc/nginx/templates/default.conf.template
COPY docker/40-config-from-env.sh /docker-entrypoint.d/40-config-from-env.sh
RUN chmod +x /docker-entrypoint.d/40-config-from-env.sh && chown nginx /usr/share/nginx/html/config.json && mkdir -p /usr/share/nginx/html/brand
ENV DASHBOARD_LISTEN=8080
EXPOSE 8080
