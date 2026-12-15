class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.793"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.793/netductor-op-darwin-arm64"
      sha256 "abb17438c816096727b2aeda94fe78181c66cc5e613812bcf351485fc3aad497"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.793/netductor-op-darwin-amd64"
      sha256 "ce1ef970a814946c7dbc0bded89de5154c7d3b131fb78fd74db62b95c6428290"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
