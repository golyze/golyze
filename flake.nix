{
  description = "golyze - Go linter for AI agents: adopt analyzers gradually, then move them into go test";

  # Not nixos-unstable, which dropped x86_64-darwin. Only the tools that unpack
  # the archive come from here, and golyze keeps no reference to them.
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.05";

  outputs =
    { nixpkgs, ... }:
    let
      release = builtins.fromJSON (builtins.readFile ./release.json);
      packages = builtins.mapAttrs (
        system: archive:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          golyze = pkgs.stdenvNoCC.mkDerivation {
            pname = "golyze";
            inherit (release) version;
            src = pkgs.fetchurl {
              url = "https://github.com/golyze/golyze/releases/download/v${release.version}/${archive.name}";
              inherit (archive) sha256;
            };
            sourceRoot = ".";
            installPhase = ''
              runHook preInstall
              install -Dm755 golyze "$out/bin/golyze"
              install -Dm644 -t "$out/share/doc/golyze" LICENSE third-party-licenses.md
              runHook postInstall
            '';
            # The binary stays the one that the release signed.
            dontFixup = true;
            doInstallCheck = true;
            installCheckPhase = ''
              [ "$("$out/bin/golyze" version)" = "golyze v${release.version}" ]
            '';
            meta = {
              description = "Go linter for AI agents: adopt analyzers gradually, then move them into go test";
              homepage = "https://github.com/golyze/golyze";
              license = pkgs.lib.licenses.mit;
              mainProgram = "golyze";
              platforms = builtins.attrNames release.archives;
              sourceProvenance = [ pkgs.lib.sourceTypes.binaryNativeCode ];
            };
          };
        in
        {
          inherit golyze;
          default = golyze;
        }
      ) release.archives;
    in
    {
      inherit packages;
      checks = packages;
    };
}
