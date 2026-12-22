class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.802"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.802/netductor-op-darwin-arm64"
      sha256 "584dec7db11295b3b5eb2f6d19e937da5351eb2abffd959b09a62d602f61052e"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.802/netductor-op-darwin-amd64"
      sha256 "0e73dc9dfedc2a890145b698c2747f41a6adfe8fcb36c70d3cf308fcd6554382"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
