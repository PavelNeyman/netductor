class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.817"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.817/netductor-op-darwin-arm64"
      sha256 "bf971cc2712e99379b8fa5abaf1e1e89bfa174e86476985cc19404d5bf14c4e8"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.817/netductor-op-darwin-amd64"
      sha256 "71ea130e2792857436d7b25bf7bee3c7d62c4c49b708141673e12afa54a1646f"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
