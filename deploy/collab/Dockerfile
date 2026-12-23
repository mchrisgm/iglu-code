# The Open Collaboration server that joins the editors of people who work in
# one igloo together (spec §12.19, docs/admin/collaboration.md). It keeps
# nothing: a room lives in memory while somebody is in it.
FROM node:22-bookworm-slim AS deps
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts

FROM gcr.io/distroless/nodejs22-debian13:nonroot
WORKDIR /app
COPY --from=deps /app/node_modules node_modules
COPY package.json start.mjs ./
CMD ["start.mjs"]
