# ============================================
# BUILD STAGE
# ============================================
FROM node:20-alpine AS builder

# Set working directory
WORKDIR /app

# Install build dependencies and OpenSSL 3
RUN apk add --no-cache \
    python3 \
    make \
    g++ \
    openssl-dev

# Copy package files
COPY package*.json ./

# Install dependencies
RUN npm ci

# Copy Prisma schema
COPY prisma ./prisma/

# Generate Prisma Client inside container
RUN npx prisma generate

# Copy source code
COPY . .

# Build TypeScript
RUN npm run build

# Remove dev dependencies
RUN npm prune --production

# ============================================
# PRODUCTION STAGE
# ============================================
FROM node:20-alpine AS production

# Install dumb-init and OpenSSL 3
RUN apk add --no-cache dumb-init openssl

# Create non-root user
RUN addgroup -g 1001 -S nodejs && \
    adduser -S nodejs -u 1001

# Set working directory
WORKDIR /app

# Set production environment
ENV NODE_ENV=production

# Copy package files
COPY package*.json ./

# Copy production dependencies from builder
COPY --from=builder --chown=nodejs:nodejs /app/node_modules ./node_modules

# Copy Prisma files (including generated client)
COPY --from=builder --chown=nodejs:nodejs /app/prisma ./prisma

# Copy built application
COPY --from=builder --chown=nodejs:nodejs /app/dist ./dist

# Switch to non-root user
USER nodejs

# Expose port
EXPOSE 3000


# Use dumb-init to handle signals properly
ENTRYPOINT ["dumb-init", "--"]

# Apply pending migrations, bring the built-in list items up to date, then
# start the application. The built-in sync never blocks the start: if it fails
# or runs out of time it rolls back and the server starts anyway. Because it
# runs on every start, a change to the built-in lists in
# src/core/database/built-ins.ts reaches production on the next deploy and
# needs the owner's approval first.
# `exec` replaces the shell with node, so node gets SIGTERM from dumb-init
# directly and can shut down gracefully.
CMD ["sh", "-c", "npx prisma migrate deploy && (node dist/scripts/sync-builtins.js || echo 'Built-in sync did not finish; starting the server anyway') && exec node dist/server.js"]
