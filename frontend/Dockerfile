# The UI image: the React build served by an unprivileged nginx that proxies
# /api to the backend. Built from this directory, as the backend's is from
# backend/.
FROM node:24.13-alpine AS build

WORKDIR /app

COPY package.json package-lock.json ./
RUN npm install -g npm@11.8.0 && npm ci

COPY . .

ARG REACT_APP_API_BASE_URL
ENV REACT_APP_API_BASE_URL=${REACT_APP_API_BASE_URL}

RUN npm run build

# Unprivileged nginx: runs as the non-root "nginx" user (UID 101) and listens
# on 8080 instead of the privileged port 80.
FROM nginxinc/nginx-unprivileged:1.31-alpine

COPY --from=build /app/build /usr/share/nginx/html
# The image's entrypoint renders the template with the environment at start,
# so the backend's host is the compose service by default and whatever the
# cluster names it when set.
COPY nginx.conf.template /etc/nginx/templates/default.conf.template
ENV BACKEND_HOST=backend
# The template's resolver is the container's own, read from resolv.conf by
# the image's entrypoint, and backend-host.envsh makes the name one it can
# resolve.
ENV NGINX_ENTRYPOINT_LOCAL_RESOLVERS=1
COPY --chmod=755 backend-host.envsh /docker-entrypoint.d/16-backend-host.envsh

EXPOSE 8080

CMD ["nginx", "-g", "daemon off;"]
