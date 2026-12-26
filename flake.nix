{
  description = "golyze - Go linter for AI agents: adopt analyzers gradually, then move them into go test";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { nixpkgs, flake-utils, ... }:
    flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = import nixpkgs { inherit system; };
      in
      {
        devShells.default = pkgs.mkShell {
          packages = with pkgs; [
            go
            # guff, which the bench compares golyze with, is a Rust project
            # that `go run ./bench tools` builds with cargo.
            cargo
            rustc
            just
            arbitre
            # arbitre checks the scripts of `run:` steps with shellcheck, and
            # skips them when it is missing.
            shellcheck-minimal
            zizmor
          ] ++ pkgs.lib.optionals pkgs.stdenv.hostPlatform.isDarwin [ pkgs.libiconv ]
          # The bench's fyne runs cgo over go-gl, GLFW and its own Wayland
          # code, which need the OpenGL, X11 and Wayland headers through
          # pkg-config; Nix's C compiler does not look in /usr/include, so
          # the system's packages would not do.
          ++ pkgs.lib.optionals pkgs.stdenv.hostPlatform.isLinux (with pkgs; [
            pkg-config
            libGL
            libx11
            libxcursor
            libxext
            libxi
            libxinerama
            libxrandr
            libxxf86vm
            libxkbcommon
            wayland
            wayland-protocols
          ]);
          # A GOROOT from outside (mise sets one) would make this Go use
          # another release's standard library.
          # `nix develop` makes a new temporary directory for every start and
          # never removes it, which left hundreds of them behind.
          shellHook = ''
            unset GOROOT
            if [ -n "$NIX_BUILD_TOP" ] && rmdir "$NIX_BUILD_TOP" 2>/dev/null; then
              export TMPDIR="''${NIX_BUILD_TOP%/*}"
              export TMP="$TMPDIR" TEMP="$TMPDIR" TEMPDIR="$TMPDIR"
              unset NIX_BUILD_TOP
            fi
          '';
        };
      });
}
