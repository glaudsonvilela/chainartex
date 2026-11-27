// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import "../src/MiniLendVault.sol";

contract MockToken {
    mapping(address => uint256) public balanceOf;
    function mint(address to, uint256 amount) external {
        balanceOf[to] += amount;
    }
    function transfer(address to, uint256 amount) external returns (bool) {
        balanceOf[msg.sender] -= amount;
        balanceOf[to] += amount;
        return true;
    }
    function transferFrom(address from, address to, uint256 amount) external returns (bool) {
        balanceOf[from] -= amount;
        balanceOf[to] += amount;
        return true;
    }
}

contract MockPair {
    uint112 public r0 = 1000 ether;
    uint112 public r1 = 2000 ether;
    function getReserves() external view returns (uint112, uint112, uint32) {
        return (r0, r1, uint32(block.timestamp));
    }
}

contract MiniLendVaultTest {
    MockToken token;
    MockPair pair;
    MiniLendVault vault;

    function setUp() public {
        token = new MockToken();
        pair = new MockPair();
        vault = new MiniLendVault(address(token), address(pair));
        token.mint(address(this), 1000 ether);
    }

    function testInitialDeposit() public {
        uint256 s = vault.deposit(100 ether);
        require(s == 100 ether, "unexpected shares");
    }

    function testDustFeeRoundingZero() public view {
        // Demonstra perda de precisão por divisão antes da multiplicação (amount < 10_000 -> fee == 0)
        uint256 fee = vault.calculateFee(9_999);
        require(fee == 0, "expected precision loss to zero");
    }
}
