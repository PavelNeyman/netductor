class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.789"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.789/netductor-op-darwin-arm64"
      sha256 "3d318ea627ac832cde3df92ccead73e223c293620b7049a644b5782b5135e6a3"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.789/netductor-op-darwin-amd64"
      sha256 "5a0d3c62b0011f92924b56c419424fd47c0f5f480625f78b4ff7125074438f7e"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
