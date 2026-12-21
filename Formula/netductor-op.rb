class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.797"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.797/netductor-op-darwin-arm64"
      sha256 "4a63bce0792e2b01480acc83e01538d78a5e246575d2e33b925de8dec1353423"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.797/netductor-op-darwin-amd64"
      sha256 "a5bfa10f57d9d98363c0c921292886a52eafbb676021aa5ba0eb9c881de64de5"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
