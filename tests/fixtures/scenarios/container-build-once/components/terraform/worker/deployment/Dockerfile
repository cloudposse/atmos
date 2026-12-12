FROM busybox:1.36 AS base
RUN echo base > /stage

FROM base AS instance
RUN echo instance > /stage
CMD ["cat", "/stage"]

FROM base AS other
RUN echo other > /stage
