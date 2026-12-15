class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.791"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.791/netductor-op-darwin-arm64"
      sha256 "5141e34e90de88e5623ccd52f89bad630ad178b66d759442495c9eae62a6f359"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.791/netductor-op-darwin-amd64"
      sha256 "ed963a0bb43834c83fc44a9d70643fc377357c6df1e9a12a2b780deac29caace"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
