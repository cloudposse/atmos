# Customize and rebuild the image

Put tools or shared shell configuration in the [Dockerfile](../Dockerfile) so
everyone who launches the container gets them. For example, create a file
named `team.bashrc` beside the Dockerfile and copy it into the root user's home:

```dockerfile
COPY team.bashrc /root/.team.bashrc
RUN echo '. /root/.team.bashrc' >> /root/.bashrc
```

Exit the previous container shell. From the example directory, replace the
container and open the rebuilt image:

```shell
atmos devcontainer shell geodesic --replace
```

Run `atmos version` inside the shell to inspect the installed CLI. Files you
edit under `/workspace` are mounted from your project.
