# golyze for Nix

This branch holds the flake of the latest [golyze](https://github.com/golyze/golyze) release:

```sh
nix profile add github:golyze/golyze/nix
```

golyze needs the `go` command, which the package does not install.

The [Install](https://github.com/golyze/golyze/blob/main/.github/workflows/install.yaml) workflow writes this branch after each release, from [`release/nix`](https://github.com/golyze/golyze/tree/main/release/nix) on `main`. Do not edit it here.
